// Package runner orchestrates accounts across browser-use sessions.
//
// One worker == one browser session at a time. Each account gets its own
// session so a failure never contaminates another account's cookies, and every
// session is stopped (refunding unused time) no matter how the run ends.
package runner

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/damironn/agentphone/internal/agent/cdp"
	"github.com/damironn/agentphone/internal/agent/flow"
	"github.com/damironn/agentphone/internal/config"
	"github.com/damironn/agentphone/internal/platform/agentphone"
	"github.com/damironn/agentphone/internal/platform/browseruse"
	"github.com/damironn/agentphone/internal/storage"
)

// Runner processes accounts with bounded concurrency.
type Runner struct {
	cfg   *config.Config
	bu    *browseruse.Client
	store *storage.Store
	// secrets persists full API keys separately from the ledger.
	secrets *storage.Secrets
	logf    func(format string, args ...any)
}

// New builds a Runner.
func New(cfg *config.Config, bu *browseruse.Client, store *storage.Store, secrets *storage.Secrets, logf func(string, ...any)) *Runner {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Runner{cfg: cfg, bu: bu, store: store, secrets: secrets, logf: logf}
}

// Stats summarizes a run.
type Stats struct {
	Total     int
	Succeeded int
	Failed    int
	Skipped   int
}

// Run processes every account, skipping ones already done when Resume is on.
func (r *Runner) Run(ctx context.Context, accounts []config.Account) (Stats, error) {
	stats := Stats{Total: len(accounts)}

	done := map[string]bool{}
	if r.cfg.Runner.Resume {
		records, err := storage.Load(r.cfg.Runner.OutDir)
		if err != nil {
			return stats, fmt.Errorf("load previous results: %w", err)
		}
		done = storage.DoneKeys(records)
	}

	type job struct {
		acc   config.Account
		index int
	}
	queue := make(chan job)
	var wg sync.WaitGroup
	var mu sync.Mutex

	workers := r.cfg.Runner.Workers
	if workers > len(accounts) {
		workers = len(accounts)
	}
	if workers < 1 {
		workers = 1
	}

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range queue {
				acc := j.acc
				if ctx.Err() != nil {
					return
				}
				if done[acc.Key()] {
					r.logf("[w%d] %s already succeeded, skipping", id, acc.Email)
					mu.Lock()
					stats.Skipped++
					mu.Unlock()
					continue
				}
				rec := r.process(ctx, id, acc, j.index)
				if r.store != nil {
					if err := r.store.Append(rec); err != nil {
						r.logf("[w%d] WARN write result for %s: %v", id, acc.Email, err)
					}
				}
				mu.Lock()
				if rec.OK {
					stats.Succeeded++
				} else {
					stats.Failed++
				}
				mu.Unlock()
			}
		}(i)
	}

	for i, acc := range accounts {
		select {
		case <-ctx.Done():
			close(queue)
			wg.Wait()
			return stats, ctx.Err()
		case queue <- job{acc: acc, index: i}:
		}
	}
	close(queue)
	wg.Wait()
	return stats, ctx.Err()
}

// process runs one account end to end on a fresh browser session.
func (r *Runner) process(ctx context.Context, workerID int, acc config.Account, index int) storage.Record {
	start := time.Now()
	rec := storage.Record{
		Email:      acc.Email,
		AccountKey: acc.Key(),
		Attempt:    1,
		Country:    r.cfg.Flow.Country,
	}

	r.logf("[w%d] ── %s", workerID, acc.Email)

	proxy := config.PickProxy(r.cfg.BrowserUse.ProxyPool, index, r.cfg.BrowserUse.ProxyRotate, r.cfg.BrowserUse.ProxyCountry)
	rec.ProxyCountry = proxy

	if r.cfg.Runner.DryRun {
		rec.OK = true
		rec.Step = "dry_run"
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		r.logf("[w%d] %s → proxy %s (dry run)", workerID, acc.Email, dash(proxy))
		return rec
	}

	if proxy != "" {
		r.logf("[w%d] proxy → %s", workerID, proxy)
	}

	sess, err := r.createSession(ctx, acc, proxy)
	if err != nil {
		rec.Step = "session_create"
		rec.Error = err.Error()
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		r.logf("[w%d] ✗ create session: %v", workerID, err)
		return rec
	}
	rec.SessionID = sess.ID
	if sess.LiveURL != nil {
		rec.LiveURL = *sess.LiveURL
	}
	r.logf("[w%d] session %s", workerID, sess.ID)

	// Always stop the session, even on panic.
	// Cancel only after Stop returns: calling stopCancel() first cancelled the
	// very context the request used, so every stop failed with
	// "context deadline exceeded" and sessions leaked until the concurrency cap
	// (429 on the next create).
	stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer func() {
		defer stopCancel()
		if err := r.bu.Stop(stopCtx, sess.ID); err != nil {
			r.logf("[w%d] WARN stop session %s: %v", workerID, sess.ID, err)
			return
		}
		r.logf("[w%d] session %s stopped", workerID, sess.ID)
	}()

	if sess.CDPURL == nil || *sess.CDPURL == "" {
		rec.Step = "session_create"
		rec.Error = "browser session returned no cdpUrl"
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		return rec
	}

	root, err := cdp.Dial(ctx, *sess.CDPURL)
	if err != nil {
		rec.Step = "cdp_connect"
		rec.Error = err.Error()
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		r.logf("[w%d] ✗ cdp: %v", workerID, err)
		return rec
	}
	defer root.Close()

	page, err := cdp.AttachToPage(ctx, root, acc.Email)
	if err != nil {
		rec.Step = "cdp_attach"
		rec.Error = err.Error()
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		r.logf("[w%d] ✗ attach: %v", workerID, err)
		return rec
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(workerID)))
	opts := flow.Options{
		APIBase:       r.cfg.Flow.APIBase,
		SiteBase:      r.cfg.Flow.SiteBase,
		TargetPath:    r.cfg.Flow.TargetPath,
		Email:         acc.Email,
		Password:      acc.Password,
		Country:       r.cfg.Flow.Country,
		AreaCode:      r.cfg.Flow.AreaCode,
		Demo:          string(r.cfg.Flow.Demo),
		StepTimeout:   r.cfg.Flow.StepTimeout,
		PollInterval:  r.cfg.Flow.PollInterval,
		Answers:       config.RandomAnswers(rng),
		CreateAPIKey:  r.cfg.Flow.CreateAPIKey,
		AllowNoNumber: r.cfg.Flow.AllowNoNumber,
	}
	fr, err := flow.New(page, opts, func(f string, a ...any) {
		r.logf("[w%d] %s", workerID, fmt.Sprintf(f, a...))
	})
	if err != nil {
		rec.Step = "flow_init"
		rec.Error = err.Error()
		rec.DurationMS = time.Since(start).Milliseconds()
		rec.At = time.Now().UTC()
		return rec
	}

	res := fr.Run(ctx)
	rec.OK = res.OK
	rec.Step = string(res.Step)
	rec.Error = res.Error
	rec.PhoneNumber = res.PhoneNumber
	// The full key goes to the 0600 secrets file; the ledger keeps a mask only.
	rec.NumberID = res.NumberID
	rec.AgentID = res.AgentID

	// Resolve the number's API ids now, while the account is known-good: this
	// is what lets `messages --number` work later without the user hunting for
	// an internal id. Failure here is a warning, not a run failure — the key
	// and number still exist and can be resolved later.
	if res.OK && res.APIKey != "" && rec.PhoneNumber != "" && rec.NumberID == "" {
		api := agentphone.New(res.APIKey, r.cfg.Flow.APIBase)
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		if num, err := api.ResolveNumber(rctx, rec.PhoneNumber); err == nil {
			rec.NumberID = num.ID
			rec.AgentID = num.AgentID
			r.logf("[w%d] number id → %s (agent %s)", workerID, num.ID, orDash(num.AgentID))
		} else {
			r.logf("[w%d] WARN resolve number id: %v", workerID, err)
		}
		cancel()
	}

	if res.APIKey != "" {
		rec.APIKeyPreview = storage.MaskKey(res.APIKey)
		if r.secrets != nil {
			if err := r.secrets.Append(storage.Secret{
				Email:  acc.Email,
				APIKey: res.APIKey,
				At:     time.Now().UTC(),
			}); err != nil {
				r.logf("[w%d] WARN could not persist api key for %s: %v", workerID, acc.Email, err)
			} else {
				rec.APIKeyFile = r.secrets.Path()
			}
		}
	}
	rec.Country = res.Country

	// Pull the number and recording from the page/session for the ledger.
	if num, err := page.PhoneNumber(context.WithoutCancel(ctx)); err == nil && num != "" && rec.PhoneNumber == "" {
		rec.PhoneNumber = num
	}
	if !res.OK {
		// Capture where it died to make failures debuggable after the fact.
		if u, err := page.CurrentURL(context.WithoutCancel(ctx)); err == nil {
			rec.Error = strings.TrimSpace(rec.Error + " | at " + u)
		}
	}

	rec.DurationMS = time.Since(start).Milliseconds()
	rec.At = time.Now().UTC()

	if rec.OK {
		r.logf("[w%d] ✓ %s number=%s", workerID, acc.Email, orDash(rec.PhoneNumber))
	} else {
		r.logf("[w%d] ✗ %s at %s: %s", workerID, acc.Email, rec.Step, rec.Error)
	}
	return rec
}

func (r *Runner) createSession(ctx context.Context, acc config.Account, proxyCountry string) (*browseruse.BrowserSession, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	yes := r.cfg.BrowserUse.SolveCaptchas
	req := browseruse.CreateBrowserRequest{
		Timeout:             r.cfg.BrowserUse.TimeoutMin,
		SolveCaptchas:       &yes,
		EnableRecording:     r.cfg.BrowserUse.EnableRecording,
		BrowserScreenWidth:  r.cfg.BrowserUse.ScreenWidth,
		BrowserScreenHeight: r.cfg.BrowserUse.ScreenHeight,
		Metadata: map[string]string{
			"project": "agentphone",
			"account": acc.Key(),
		},
	}
	if proxyCountry != "" {
		req.Metadata["proxy"] = proxyCountry
	}
	if proxyCountry != "" && strings.ToLower(proxyCountry) != "none" {
		req.ProxyCountryCode = &proxyCountry
	}

	// The idempotency key must identify *this* create attempt: v4 rejects a
	// key reused with a different body (422), which happens as soon as the
	// session timeout changes between runs. Include the body's shape and a
	// per-attempt nonce so retries stay distinct.
	baseKey := fmt.Sprintf("agentphone-%s-%d-%d", acc.Key(), time.Now().Unix(), req.Timeout)

	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		sess, err := r.bu.Create(ctx, req, fmt.Sprintf("%s-%d", baseKey, attempt))
		if err == nil {
			return sess, nil
		}
		lastErr = err
		var apiErr *browseruse.Error
		if errors.As(err, &apiErr) && apiErr.Status < 500 {
			break // 4xx will not improve on retry
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return nil, lastErr
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// dash renders an empty string as a dash for logs.
func dash(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
