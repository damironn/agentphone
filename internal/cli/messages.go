package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/damironn/agentphone/internal/config"
	"github.com/damironn/agentphone/internal/platform/agentphone"
	"github.com/damironn/agentphone/internal/storage"
)

// cmdMessages reads inbound messages for one number.
//
// Usage is by phone number, not by account: the number is what a person
// actually knows ("which number got the SMS?"), while email is just how the
// account was signed up. The API id is resolved from the number.
func cmdMessages(ctx context.Context, args []string) int {
	fs := newFlagSet("messages")
	number := fs.String("number", "", "phone number, e.g. +14155550199")
	limit := fs.Int("limit", 20, "max messages to show")
	jsonOut := fs.Bool("json", false, "print raw JSON")
	watch := fs.Duration("watch", 0, "poll for new messages every interval (e.g. 5s)")
	follow := fs.Bool("follow", false, "with --watch: print messages already present before watching")
	if err := fs.Parse(args); err != nil {
		return exitFor(err)
	}
	if strings.TrimSpace(*number) == "" {
		fmt.Fprintln(os.Stderr, "usage: agentphone messages --number +1XXXXXXXXXX [--limit N] [--json] [--watch 5s]")
		return 2
	}
	// Validate watch settings before any network work or header printing, so a
	// misconfiguration produces one clear error rather than partial output.
	if *watch > 0 && *watch < time.Second {
		fmt.Fprintln(os.Stderr, "--watch interval too small; use at least 1s (e.g. --watch 5s)")
		return 2
	}
	if *follow && *watch == 0 {
		fmt.Fprintln(os.Stderr, "--follow only applies with --watch")
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}

	// Find which account owns this number: the ledger knows, and the key lives
	// in the secrets file.
	records, err := storage.Load(cfg.Runner.OutDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load results:", err)
		return 1
	}
	want := agentphone.NormalizeNumber(*number)
	if want == "" {
		fmt.Fprintln(os.Stderr, "not a phone number:", *number)
		return 2
	}

	owner := ""
	for _, r := range records {
		if !r.OK {
			continue
		}
		if agentphone.NormalizeNumber(r.PhoneNumber) == want {
			owner = r.Email
		}
	}

	keys, err := storage.LoadSecrets(cfg.Runner.OutDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load secrets:", err)
		return 1
	}
	if owner == "" {
		// Not in this ledger: try any stored key, since the number may belong to
		// an account registered from another workspace directory.
		var emails []string
		for e := range keys {
			emails = append(emails, e)
		}
		fmt.Fprintf(os.Stderr, "number %s is not in %s/results.jsonl\n", want, cfg.Runner.OutDir)
		if len(emails) > 0 {
			fmt.Fprintf(os.Stderr, "trying %d stored key(s)…\n", len(emails))
		} else {
			fmt.Fprintln(os.Stderr, "no API keys stored in this workspace")
			return 1
		}
		owner = emails[0]
	}

	key := keys[owner]
	if key == "" {
		fmt.Fprintf(os.Stderr, "no API key stored for %s\n", owner)
		return 1
	}

	c := agentphone.New(key, cfg.Flow.APIBase)
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	num, err := c.ResolveNumber(rctx, want)
	if err != nil {
		fmt.Fprintln(os.Stderr, "resolve number:", err)
		return 1
	}
	msgs, err := c.Messages(rctx, num.ID, *limit)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read messages:", err)
		if agentphone.StatusOf(err) == 401 {
			fmt.Fprintln(os.Stderr, "(the stored key was rejected — it may have been rotated)")
		}
		return 1
	}

	if *jsonOut && *watch == 0 {
		printMessagesJSON(msgs)
		return 0
	}

	header := fmt.Sprintf("number : %s  (%s, %s)\naccount: %s\nid     : %s\n",
		num.PhoneNumber, num.Status, num.Type, owner, num.ID)
	if num.AgentID != "" {
		header += fmt.Sprintf("agent  : %s\n", num.AgentID)
	}
	fmt.Print(header)

	if *watch > 0 {
		return watchMessages(ctx, c, num.ID, *watch, *limit, *follow, *jsonOut)
	}

	printMessages(msgs)
	return 0
}

// watchMessages polls for new messages and prints only ones not seen before.
//
// Polling is the right first choice here: inbound SMS is already readable, the
// endpoint exposes stable message ids for de-duplication, and there is no
// webhook to host or secure. It costs one request per interval per number.
func watchMessages(ctx context.Context, c *agentphone.Client, numberID string, every time.Duration, limit int, follow, jsonOut bool) int {
	if every < time.Second {
		fmt.Fprintln(os.Stderr, "--watch interval too small; use at least 1s")
		return 2
	}

	seen := make(map[string]bool)
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	if !follow {
		// Baseline: everything already there is considered handled, so only
		// messages arriving after start are printed.
		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if msgs, err := c.Messages(initCtx, numberID, limit); err == nil {
			for _, m := range msgs {
				seen[m.ID] = true
			}
			fmt.Fprintf(os.Stderr, "watching for new messages every %s (baseline %d seen)\n", every, len(seen))
		}
		cancel()
	} else {
		fmt.Fprintf(os.Stderr, "watching every %s; existing messages will be shown first\n", every)
	}

	failures := 0
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr, "\nstopped")
			return 0
		case <-ticker.C:
		}

		pollCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		msgs, err := c.Messages(pollCtx, numberID, limit)
		cancel()
		if err != nil {
			failures++
			// Transient errors are expected; back off instead of dying so a
			// brief network blip does not end a long watch.
			fmt.Fprintf(os.Stderr, "poll error (%d): %v\n", failures, err)
			if agentphone.StatusOf(err) == 401 {
				fmt.Fprintln(os.Stderr, "key rejected — stopping")
				return 1
			}
			continue
		}
		failures = 0

		// The API returns newest first; print oldest-first so output reads
		// chronologically.
		var fresh []agentphone.Message
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			if m.ID != "" && seen[m.ID] {
				continue
			}
			if m.ID != "" {
				seen[m.ID] = true
			}
			fresh = append(fresh, m)
		}
		if len(fresh) == 0 {
			continue
		}
		if jsonOut {
			printMessagesJSON(fresh)
		} else {
			printMessages(fresh)
		}
	}
}

func printMessagesJSON(msgs []agentphone.Message) {
	b, _ := json.Marshal(msgs)
	fmt.Println(string(b))
}

func printMessages(msgs []agentphone.Message) {
	if len(msgs) == 0 {
		fmt.Println("no messages yet")
		fmt.Println("inbound SMS works immediately; outbound needs 10DLC registration")
		return
	}
	fmt.Printf("%d message(s), newest first:\n", len(msgs))
	for _, m := range msgs {
		dir := "IN  "
		if strings.EqualFold(m.Direction, "outbound") {
			dir = "OUT "
		}
		from := m.FromNumber
		if from == "" {
			from = "-"
		}
		fmt.Printf("\n[%s] %s ← %s (%s)\n", dir, m.ReceivedAt, from, m.Channel)
		for _, line := range strings.Split(m.Body, "\n") {
			fmt.Println("   ", line)
		}
	}
}
