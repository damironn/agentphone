package flow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/damironn/agentphone/internal/config"
)

// Runner executes the AgentPhone signup flow on one browser page.
type Runner struct {
	b    Browser
	opts Options
	logf func(format string, args ...any)
	// number is the phone number captured during provisioning, if any.
	number string
	// apiKey is the key generated in Settings, if CreateAPIKey was set.
	apiKey string
	// numberID and agentID identify the purchased number in the API.
	numberID string
	agentID  string
}

// New builds a Runner. logf may be nil.
func New(b Browser, opts Options, logf func(string, ...any)) (*Runner, error) {
	if b == nil {
		return nil, fmt.Errorf("flow: nil browser")
	}
	if opts.Email == "" || opts.Password == "" {
		return nil, fmt.Errorf("flow: email and password are required")
	}
	if opts.StepTimeout <= 0 {
		opts.StepTimeout = 45 * time.Second
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 2 * time.Second
	}
	// Country is required and restricted to the two cards the UI offers; an
	// explicit but unsupported value must fail loudly rather than silently
	// fall back to a default the caller did not ask for.
	if opts.Country == "" {
		return nil, fmt.Errorf("flow: country is required (US or CA)")
	}
	if _, err := countryCardLabel(opts.Country); err != nil {
		return nil, fmt.Errorf("flow: %w", err)
	}
	if opts.Demo == "" {
		opts.Demo = "skip"
	}
	if opts.Answers.UseCase.Value == "" {
		opts.Answers = config.RandomAnswers(nil)
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Runner{b: b, opts: opts, logf: logf}, nil
}

// Run executes every step in order and returns the outcome. A failure records
// the step it stopped at; the caller decides whether to retry.
func (r *Runner) Run(ctx context.Context) Result {
	res := Result{StartedAt: time.Now().UTC(), Country: r.opts.Country}

	steps := []struct {
		name Step
		fn   func(context.Context) error
	}{
		{StepLanding, r.stepLanding},
		{StepGoogleAuth, r.stepGoogleAuth},
		{StepEmail, r.stepEmail},
		{StepPassword, r.stepPassword},
		{StepConsent, r.stepConsent},
		{StepCallback, r.stepCallback},
		{StepOnboarding, r.stepOnboarding},
		{StepProvisioning, r.stepProvisioning},
		{StepDemo, r.stepDemo},
		{StepAPIKey, r.stepAPIKey},
	}

	for _, s := range steps {
		res.Step = s.name
		r.logf("→ %s", s.name)
		if err := r.withTimeout(ctx, s.fn); err != nil {
			res.OK = false
			res.Error = err.Error()
			res.FinalURL, _ = r.b.CurrentURL(context.WithoutCancel(ctx))
			res.EndedAt = time.Now().UTC()
			return res
		}
	}

	res.PhoneNumber = r.number
	res.APIKey = r.apiKey
	res.NumberID = r.numberID
	res.AgentID = r.agentID
	if r.number == "" && !r.opts.AllowNoNumber {
		res.OK = false
		res.Step = StepProvisioning
		res.Error = "flow completed without a phone number"
		res.EndedAt = time.Now().UTC()
		return res
	}
	res.OK = true
	res.Step = StepDone
	res.FinalURL, _ = r.b.CurrentURL(context.WithoutCancel(ctx))
	res.EndedAt = time.Now().UTC()
	return res
}

// withTimeout bounds a single step without cancelling everything on transient
// slowness; the step returns its own error which the runner records.
func (r *Runner) withTimeout(parent context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, r.opts.StepTimeout)
	defer cancel()
	return fn(ctx)
}

func (r *Runner) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Landing loads the signup page.
func (r *Runner) stepLanding(ctx context.Context) error {
	url := strings.TrimRight(r.opts.SiteBase, "/") + r.opts.TargetPath
	if err := r.b.Navigate(ctx, url); err != nil {
		return fmt.Errorf("open signup page: %w", err)
	}
	if err := r.b.WaitDocumentReady(ctx); err != nil {
		return fmt.Errorf("wait for signup page: %w", err)
	}
	if err := r.b.WaitFor(ctx, "signup buttons", `[...document.querySelectorAll('button,a')].some(e=>/Continue with Google/i.test(e.innerText))`); err != nil {
		return err
	}
	return nil
}

// GoogleAuth clicks "Continue with Google" and waits for the identity page.
func (r *Runner) stepGoogleAuth(ctx context.Context) error {
	if err := r.clickText(ctx, `^Continue with Google$`); err != nil {
		return err
	}
	if _, err := r.b.WaitURL(ctx, "accounts.google.com"); err != nil {
		return fmt.Errorf("google auth did not start: %w", err)
	}
	return nil
}

// Email submits the Gmail/GSuite address.
func (r *Runner) stepEmail(ctx context.Context) error {
	if err := r.b.WaitFor(ctx, "email field", `document.querySelector('#identifierId, input[name="identifier"]')`); err != nil {
		return err
	}
	if err := r.typeInto(ctx, `#identifierId`, r.opts.Email); err != nil {
		return r.describeState(ctx, "could not fill email")
	}
	if err := r.sleep(ctx, 400*time.Millisecond); err != nil {
		return err
	}
	if err := r.clickText(ctx, `^(Next|Berikutnya|Lanjut)$`); err != nil {
		// Some locales render Next as a bare button with id next.
		if res, e2 := r.b.EvalString(ctx, `
			const b=document.querySelector('#identifierNext, [id="identifierNext"] button');
			if(!b) return 'missing'; b.click(); return 'clicked';`); e2 != nil || res != "clicked" {
			return err
		}
	}
	if _, err := r.b.WaitURL(ctx, "signin"); err != nil {
		return nil // the URL never changes on Google; the password step re-checks
	}
	return nil
}

// Password submits the password and waits for consent/redirect.
func (r *Runner) stepPassword(ctx context.Context) error {
	// Google keeps the previous step's hidden inputs in the DOM, so a plain
	// querySelector('input[type="password"]') can hit the invisible
	// "hiddenPassword" field. Wait for a visible one, preferring #Passwd.
	if err := r.b.WaitFor(ctx, "visible password field", `
		(() => {
			const el = document.querySelector('#Passwd') ||
			           [...document.querySelectorAll('input[type="password"]')]
			             .find(i => i.offsetParent !== null && i.getBoundingClientRect().width > 0);
			return !!(el && !el.disabled);
		})()`); err != nil {
		return r.describeState(ctx, "password field never appeared")
	}
	if err := r.typeInto(ctx, `#Passwd, input[type="password"][name="Passwd"]`, r.opts.Password); err != nil {
		return r.describeState(ctx, "could not fill password")
	}
	if err := r.sleep(ctx, 400*time.Millisecond); err != nil {
		return err
	}
	if res, err := r.b.EvalString(ctx, helperPrefix+`
		const b = document.querySelector('#passwordNext button') ||
		          document.querySelector('#passwordNext') ||
		          [...document.querySelectorAll('button')]
		            .find(x => x.offsetParent !== null && /^(Next|Berikutnya|Lanjut)$/i.test((x.innerText||'').trim()));
		if (!b) return 'missing';
		b.scrollIntoView({block:'center'});
		b.click();
		return 'clicked';`); err != nil || res != "clicked" {
		return r.describeState(ctx, "could not submit password")
	}
	return nil
}

// Consent accepts the OAuth consent screen if Google shows one.
func (r *Runner) stepConsent(ctx context.Context) error {
	// Google interposes "speedbump" pages between password and the redirect:
	// workspacetermsofservice for Workspace accounts, plus occasional
	// confirm-your-profile screens. Each one is a single button click, but the
	// page identity differs, so handle them generically until we leave Google.
	// Google's interstitials use varied copy: "I understand" on the Workspace
	// ToS speedbump, "Continue"/"Allow" on OAuth consent, "Got it" elsewhere.
	// Match a set of affirmatives rather than one exact string.
	const acceptJS = `
		const labels = /^(I understand|Accept|Accept all|I agree|Agree|Agree to all|Continue|Allow|Allow all|Got it|OK|Yes|Setuju|Lanjutkan|Izinkan|Saya mengerti)$/i;
		const candidates = [...document.querySelectorAll('button, [role="button"], input[type="submit"], div[role="button"]')]
			.filter(b => b.offsetParent !== null && !b.disabled);
		const hit = candidates.find(b => labels.test((b.innerText || b.value || '').trim()));
		if (!hit) return 'none:' + candidates.map(b => (b.innerText || b.value || '').trim()).filter(Boolean).slice(0,8).join(' | ');
		hit.scrollIntoView({block:'center'});
		hit.click();
		return 'clicked';`

	deadline := time.Now().Add(r.opts.StepTimeout)
	lastPath := ""
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		href, err := r.b.CurrentURL(ctx)
		if err != nil {
			// Mid-navigation the execution context is swapped; retry.
			if err := r.sleep(ctx, r.opts.PollInterval); err != nil {
				return err
			}
			continue
		}

		// Only the path identifies the page: Google's speedbump URL carries
		// continue=.../consent... in the query string, so matching the raw href
		// makes a speedbump look like a consent screen.
		path := href
		if i := strings.Index(href, "?"); i > 0 {
			path = href[:i]
		}

		switch {
		case strings.Contains(path, "agentphone.ai/auth/callback"),
			strings.Contains(path, "agentphone.ai/dashboard"):
			return nil
		case !strings.Contains(path, "accounts.google.com") && !strings.Contains(path, "/signin/"):
			// Anywhere else is the app taking over; let the next step judge it.
			return nil
		}
		if path != lastPath {
			r.logf("   google step: %s", path)
			lastPath = path
			// Log what the page offers the first time we see it; this is the
			// main diagnostic when Google changes an interstitial.
			// Log buttons only: on ToS interstitials the links are numerous and
			// would push the actual action out of view.
			snapshot, _ := r.b.EvalString(ctx, `return JSON.stringify(
				[...document.querySelectorAll('button,[role=button],input[type=submit],div[role=button]')]
					.map(b => ({ tag: b.tagName, id: b.id, t: (b.innerText || b.value || '').trim().slice(0, 40), vis: b.offsetParent !== null, dis: !!b.disabled }))
					.filter(b => b.t || b.id).slice(0, 15))`)
			r.logf("   controls: %s", truncate(snapshot, 700))
		}

		// Try to clear whatever Google is showing before moving on.
		res, err := r.b.EvalString(ctx, helperPrefix+acceptJS)
		if err != nil {
			r.logf("   accept attempt error: %v", err)
		}
		if err == nil && res == "clicked" {
			r.logf("   accepted google interstitial")
			if err := r.sleep(ctx, 800*time.Millisecond); err != nil {
				return err
			}
			continue
		}
		// A speedbump renders "Loading …" first and only then its buttons.
		// Give it time before concluding manual input is required.
		if err == nil && strings.HasPrefix(res, "none:") && strings.Contains(lastPath, "speedbump") {
			loading, _ := r.b.EvalBool(ctx, `
				return /Loading/i.test(document.body.innerText || '') || !document.querySelectorAll('button').length;`)
			if loading {
				if err := r.sleep(ctx, 800*time.Millisecond); err != nil {
					return err
				}
				continue
			}
			// No accept button: report the actual controls so the fix is obvious.
			dump, _ := r.b.EvalString(ctx, `return JSON.stringify({
				text: (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,300),
				controls: [...document.querySelectorAll('button,[role=button],a,input[type=submit]')]
					.map(b=>({tag:b.tagName, t:(b.innerText||b.value||'').trim(), id:b.id, vis:b.offsetParent!==null}))
					.filter(b=>b.t||b.id).slice(0,12)
			})`)
			return fmt.Errorf("google interstitial %s needs manual input; controls=%s", lastPath, dump)
		}

		if err := r.sleep(ctx, r.opts.PollInterval); err != nil {
			return err
		}
	}
	return fmt.Errorf("google consent/speedbump did not clear within %s (last=%s)", r.opts.StepTimeout, lastPath)
}

// Callback waits for the OAuth round-trip to land on the AgentPhone app.
func (r *Runner) stepCallback(ctx context.Context) error {
	if _, err := r.b.WaitURL(ctx, "agentphone.ai"); err != nil {
		return fmt.Errorf("oauth callback never returned to AgentPhone: %w", err)
	}
	if err := r.b.WaitDocumentReady(ctx); err != nil {
		return err
	}

	// After Google redirects to /auth/callback?code=…, the SPA POSTs the code to
	// /auth/exchange-code, stores the token, then routes to /dashboard. Waiting
	// only for "did we land on agentphone.ai" would return before the exchange
	// finishes, so watch for the destination route or a visible error instead.
	err := r.b.WaitFor(ctx, "session established", `(() => {
		const p = location.pathname;
		if (p.startsWith('/dashboard')) return true;
		const t = (document.body.innerText || '');
		if (/Signing you in/i.test(t)) return false;
		if (/\/(dashboard|onboarding)/.test(p)) return true;
		return /(Welcome to AgentPhone|Let's get you a phone number)/i.test(t);
	})()`)
	if err != nil {
		// Surface the app's own error page when the exchange failed.
		msg, _ := r.b.EvalString(ctx, `return (document.body.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 200)`)
		href, _ := r.b.CurrentURL(ctx)
		return fmt.Errorf("session not established after oauth (url=%s, page=%q): %w", href, msg, err)
	}
	return nil
}

// Onboarding answers the four questions and submits.
func (r *Runner) stepOnboarding(ctx context.Context) error {
	welcome := `/(Welcome to AgentPhone)/i.test(document.body.innerText)`
	ok, err := r.b.EvalBool(ctx, "return "+welcome)
	if err != nil {
		return err
	}
	if !ok {
		// Already onboarded (returning account): nothing to answer.
		r.logf("   onboarding form not shown; skipping")
		return nil
	}

	answers := r.opts.Answers
	fields := []struct {
		label  string
		option string
	}{
		{"What are you building?", answers.UseCase.Label},
		{"How do you plan to use AgentPhone?", answers.IntegrationMethod.Label},
		{"What matters most to you?", answers.PriorityFeature.Label},
		{"How did you find us?", answers.ReferralSource.Label},
	}
	for _, f := range fields {
		if err := r.selectByLabel(ctx, f.label, f.option); err != nil {
			return fmt.Errorf("answer %q: %w", f.label, err)
		}
		r.logf("   %s → %s", f.label, f.option)
		if err := r.sleep(ctx, 250*time.Millisecond); err != nil {
			return err
		}
	}

	// Hard gate: all four dropdowns must show a value, not the placeholder.
	// getServerSnapshot: the form's submit requires the same condition, so
	// clicking earlier only produces a silent no-op.
	filled := `(() => {
		const labels = [...document.querySelectorAll('label')];
		const want = ["What are you building?", "How do you plan to use AgentPhone?",
		              "What matters most to you?", "How did you find us?"];
		const missing = [];
		for (const t of want) {
			const l = labels.find(x => (x.innerText||'').trim().split('\n')[0].trim() === t);
			if (!l) { missing.push(t + ' (no field)'); continue; }
			const btn = l.parentElement.querySelector('button[type="button"]') || l.parentElement.querySelector('button');
			const shown = btn ? (btn.innerText||'').trim() : '';
			if (!shown || /^Select\.\.\.$/i.test(shown)) missing.push(t);
		}
		return missing.length ? 'missing:' + missing.join(' ; ') : 'all_set';
	})()`
	state, err := r.b.EvalString(ctx, "return "+filled)
	if err != nil {
		return fmt.Errorf("check onboarding answers: %w", err)
	}
	if state != "all_set" {
		return fmt.Errorf("onboarding not fully answered: %s", state)
	}

	if err := r.clickText(ctx, `^(Continue|Get started|Finish|Save|Submit)$`); err != nil {
		return fmt.Errorf("submit onboarding: %w", err)
	}
	return r.b.WaitFor(ctx, "post-onboarding screen", `
		/(Let's get you a phone number|Try AgentPhone live|Your number is live)/i.test(document.body.innerText)`)
}

// Provisioning buys the number with the chosen country.
func (r *Runner) stepProvisioning(ctx context.Context) error {
	// The number screen appears right after onboarding, but the SPA may still be
	// rendering. Wait briefly for it rather than concluding the account already
	// has a number.
	onCountry := `/Let's get you a phone number|Where do you want your number/i.test(document.body.innerText)`
	ok, err := r.b.EvalBool(ctx, "return "+onCountry)
	if err != nil {
		return err
	}
	if !ok {
		waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := r.b.WaitFor(waitCtx, "number screen", onCountry); err != nil {
			// Returning accounts finish onboarding on an earlier run and land
			// straight on the dashboard. Buy from there instead of giving up.
			existing, _ := r.b.EvalString(ctx, `
				const m = (document.body.innerText || '').match(/\+1\s?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4}/);
				return m ? m[0].replace(/[^\d+]/g, '') : '';`)
			if existing != "" {
				r.number = existing
				r.logf("   account already has a number: %s", existing)
				return nil
			}
			r.logf("   no number yet; buying from the dashboard")
			return r.buyFromDashboard(ctx)
		}
	}

	if err := r.selectCountry(ctx); err != nil {
		return err
	}

	if r.opts.AreaCode != "" {
		// The real form labels it "Area code (optional)" with a "+1" prefix.
		if err := r.typeInto(ctx, `input[placeholder*="Area code" i], input[name="areaCode"]`, r.opts.AreaCode); err != nil {
			r.logf("   area code field not found; using auto-assign")
		}
	}

	if err := r.clickText(ctx, `^(Get my number|Get number|Continue|Buy number|Purchase|Confirm)$`); err != nil {
		btns, _ := r.b.EvalString(ctx, `return JSON.stringify(
			[...document.querySelectorAll('button')]
				.map(b => ({ t: (b.innerText || '').trim(), vis: b.offsetParent !== null, dis: !!b.disabled }))
				.filter(b => b.t).slice(0, 15))`)
		return fmt.Errorf("request number: %w (buttons=%s)", err, btns)
	}

	if err := r.b.WaitFor(ctx, "number provisioned", `
		/(Try AgentPhone live|Your number is live|\+1\s?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4})/i.test(document.body.innerText)`); err != nil {
		return fmt.Errorf("number was not provisioned: %w", err)
	}

	// Read the assigned number while the confirmation screen is still up.
	num, _ := r.b.EvalString(ctx, `
		const m = (document.body.innerText || '').match(/\+1\s?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4}/);
		return m ? m[0].replace(/[^\d+]/g, '') : '';`)
	if num != "" {
		r.number = num
		r.logf("   number → %s", num)
	} else {
		r.logf("   purchase screen reached but no number text found")
	}
	return nil
}

// selectCountry clicks the US or Canada card and verifies it became the active
// card. Only these two exist in the picker; anything else fails before a
// session is spent on it.
func (r *Runner) selectCountry(ctx context.Context) error {
	countryLabel, err := countryCardLabel(r.opts.Country)
	if err != nil {
		return err
	}

	// The country is a pair of large card buttons. Click the one whose text
	// contains the country label, then confirm it is the selected card (the
	// chosen card carries the green border class).
	// Each card is <button> with a flag span and a title div whose text is
	// exactly "United States" / "Canada". The card's full text also contains
	// "+1 numbers · SMS + Voice", so match the title node, not the whole card.
	pick := fmt.Sprintf(`
		const titles = [...document.querySelectorAll('button div')]
			.filter(d => window.__apHelpers.visible(d) && d.className.includes('font-semibold'));
		const want = %q.toLowerCase();
		const title = titles.find(d => (d.innerText || '').trim().toLowerCase() === want);
		if (!title) return 'no_card:' + titles.map(d => (d.innerText||'').trim()).join(' | ');
		const card = title.closest('button');
		if (!card) return 'no_card_button';
		card.scrollIntoView({block:'center'});
		card.click();
		return 'clicked';`, countryLabel)

	res, err := r.b.EvalString(ctx, exprWithHelpers(pick))
	if err != nil {
		return fmt.Errorf("select country %s: %w", countryLabel, err)
	}
	if res != "clicked" {
		return fmt.Errorf("select country %s: %s", countryLabel, res)
	}

	// Verify selection: the active card uses border-[var(--green)].
	if err := r.sleep(ctx, 300*time.Millisecond); err != nil {
		return err
	}
	// The selected card carries border-[var(--green)] and an aria-ish check
	// mark; confirm that active card is the one we wanted.
	// Compare the active card's title div (font-semibold), not the button's
	// innerText: that starts with the flag emoji and carries the subtitle, so a
	// prefix match on it never succeeds.
	verify := fmt.Sprintf(`
		const want = %q.toLowerCase();
		const cards = [...document.querySelectorAll('button')]
			.filter(b => (b.className || '').includes('rounded-xl') && b.className.includes('border-2'));
		if (!cards.length) return 'no_cards';
		const active = cards.filter(b => (b.className || '').includes('border-[var(--green)]'));
		if (!active.length) return 'no_active_card';
		const titles = active.map(b => {
			const t = [...b.querySelectorAll('div')].find(d => (d.className || '').includes('font-semibold'));
			return ((t ? t.innerText : b.innerText) || '').trim().toLowerCase();
		});
		return titles.some(t => t === want) ? 'ok' : ('wrong_is_selected:' + titles.join(' / '));`, countryLabel)

	got, err := r.b.EvalString(ctx, exprWithHelpers(verify))
	if err != nil {
		return fmt.Errorf("verify country %s: %w", countryLabel, err)
	}
	if got != "ok" {
		return fmt.Errorf("country %s not selected (%s)", countryLabel, got)
	}
	r.logf("   country → %s", countryLabel)
	return nil
}

// buyFromDashboard purchases a number from the logged-in dashboard, used when
// the onboarding number screen is skipped (returning accounts).
func (r *Runner) buyFromDashboard(ctx context.Context) error {
	if err := r.b.Navigate(ctx, strings.TrimRight(r.opts.SiteBase, "/")+"/numbers"); err != nil {
		return fmt.Errorf("open numbers page: %w", err)
	}
	if err := r.b.WaitDocumentReady(ctx); err != nil {
		return err
	}
	if err := r.sleep(ctx, 2*time.Second); err != nil {
		return err
	}

	// /numbers opens the purchase dialog on its own for an account with no
	// number, so "Get my number" is already present. Only click a button to
	// open the dialog when it is closed; otherwise skip straight to buying.
	// The dialog is identified by its pre-pick controls: the US/CA country
	// cards together with a "Get my number" action. "Create … Number" only
	// renders after a country is chosen, so it cannot signal an open dialog.
	dialogOpen, err := r.b.EvalBool(ctx, `
		const btns = [...document.querySelectorAll('button')]
			.filter(b => b.offsetParent !== null)
			.map(b => (b.innerText || '').replace(/\s+/g, ' ').trim());
		const hasCards = btns.some(t => /^\S+\s*United States\b/i.test(t)) &&
		                 btns.some(t => /^\S+\s*Canada\b/i.test(t));
		const hasBuy = btns.some(t => /^Get my number$/i.test(t));
		return hasCards && hasBuy;`)
	if err != nil {
		return fmt.Errorf("detect purchase dialog: %w", err)
	}
	if !dialogOpen {
		if err := r.clickText(ctx, `^(Get a number|Add number|Buy a number|New number)$`); err != nil {
			btns, _ := r.b.EvalString(ctx, `return JSON.stringify(
				[...document.querySelectorAll('button, a')]
					.map(b => (b.innerText || '').trim()).filter(Boolean).slice(0, 20))`)
			return fmt.Errorf("no purchase button on /numbers: %w (buttons=%s)", err, btns)
		}
		if err := r.sleep(ctx, 1200*time.Millisecond); err != nil {
			return err
		}
	} else {
		r.logf("   purchase dialog already open")
	}

	// The purchase dialog has its own markup; snapshot it before acting.
	dialog, _ := r.b.EvalString(ctx, `return JSON.stringify({
		text: (document.body.innerText||'').replace(/\s+/g,' ').slice(0, 400),
		buttons: [...document.querySelectorAll('button')].map(b=>({t:(b.innerText||'').trim(), vis:b.offsetParent!==null})).filter(b=>b.t).slice(0,20),
		inputs: [...document.querySelectorAll('input,select')].map(i=>({tag:i.tagName, name:i.name, ph:i.placeholder, type:i.type})).slice(0,10)
	})`)
	r.logf("   dialog: %s", truncate(dialog, 900))

	if err := r.selectDialogCountry(ctx); err != nil {
		return fmt.Errorf("country in purchase dialog: %w", err)
	}
	if r.opts.AreaCode != "" {
		_ = r.typeInto(ctx, `input[placeholder*="Area code" i], input[name="areaCode"]`, r.opts.AreaCode)
	}
	if err := r.clickText(ctx, `^Create .*Number$`); err != nil {
		btns, _ := r.b.EvalString(ctx, `return JSON.stringify(
			[...document.querySelectorAll('button')]
				.map(b => (b.innerText || '').trim()).filter(Boolean).slice(0, 20))`)
		return fmt.Errorf("confirm purchase: %w (buttons=%s)", err, btns)
	}

	if err := r.b.WaitFor(ctx, "number assigned", `
		/\+1\s?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4}/.test(document.body.innerText || '')`); err != nil {
		return fmt.Errorf("purchase did not yield a number: %w", err)
	}
	num, _ := r.b.EvalString(ctx, `
		const m = (document.body.innerText || '').match(/\+1\s?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4}/);
		return m ? m[0].replace(/[^\d+]/g, '') : '';`)
	if num != "" {
		r.number = num
		r.logf("   number → %s", num)
	}
	return nil
}

// selectDialogCountry picks the country inside the "New Number" dialog.
// Its cards are flat buttons whose text is "<flag>\n<Country>\n<prefix>", and
// selection is confirmed with "Create <flag> Number".
func (r *Runner) selectDialogCountry(ctx context.Context) error {
	label, err := countryCardLabel(r.opts.Country)
	if err != nil {
		return err
	}
	res, err := r.b.EvalString(ctx, exprWithHelpers(fmt.Sprintf(`
		const cards = [...document.querySelectorAll('button')]
			.filter(b => window.__apHelpers.visible(b) &&
				new RegExp('^\\S+\\s*' + %q + '\\s*\\+\\d', 'i').test((b.innerText || '').replace(/\n/g, ' ').trim()) ||
				((b.innerText || '').replace(/\n/g, ' ').includes(%q) && /\+\d/.test(b.innerText || '')));
		if (!cards.length) {
			return 'no_card:' + [...document.querySelectorAll('button')]
				.map(b => (b.innerText || '').replace(/\n/g, ' ').trim()).filter(Boolean).slice(0, 10).join(' | ');
		}
		cards[0].scrollIntoView({block:'center'});
		cards[0].click();
		return 'ok';`, label, label)))
	if err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("card for %s not found (%s)", label, res)
	}

	// The card click must actually select it: the dialog only renders its
	// "Create … Number" action once a country is chosen. Verify before the
	// caller looks for that action, otherwise it fails one step too late with
	// a confusing "element not found".
	if err := r.sleep(ctx, 400*time.Millisecond); err != nil {
		return err
	}
	selected, err := r.b.EvalBool(ctx, `
		return [...document.querySelectorAll('button')]
			.some(b => b.offsetParent !== null && /^Create\b.*Number$/i.test((b.innerText||'').replace(/\s+/g,' ').trim()));`)
	if err != nil {
		return fmt.Errorf("verify country selection: %w", err)
	}
	if !selected {
		state, _ := r.b.EvalString(ctx, `return JSON.stringify({
			buttons: [...document.querySelectorAll('button')]
				.map(b => (b.innerText||'').replace(/\s+/g,' ').trim()).filter(Boolean).slice(0, 12)
		})`)
		return fmt.Errorf("country %s did not register (no Create action); state=%s", label, state)
	}
	return nil
}

// countryCardLabel maps the configured country to the card label the UI shows.
// Only US and Canada exist in the picker.
func countryCardLabel(country string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(country)) {
	case "US", "USA", "UNITED STATES":
		return "United States", nil
	case "CA", "CAN", "CANADA":
		return "Canada", nil
	default:
		return "", fmt.Errorf("country %q is not offered; use US or CA", country)
	}
}

// stepAPIKey creates a fresh API key in Settings and reads it back.
//
// The key is displayed exactly once, in <code id="new-api-key-value">, right
// after clicking "New Key"; the panel warns it cannot be shown again. So the
// value is captured from the DOM immediately, and a run without a key is a
// failure — a key that silently did not get created is worse than no run.
func (r *Runner) stepAPIKey(ctx context.Context) error {
	if !r.opts.CreateAPIKey {
		r.logf("   api key creation disabled; skipping")
		return nil
	}

	if err := r.b.Navigate(ctx, strings.TrimRight(r.opts.SiteBase, "/")+"/settings"); err != nil {
		return fmt.Errorf("open settings: %w", err)
	}
	if err := r.b.WaitDocumentReady(ctx); err != nil {
		return err
	}

	// The settings page loads keys asynchronously; wait for its header.
	if err := r.b.WaitFor(ctx, "api keys panel", `
		/(Manage your API keys|\bAPI Keys\b)/i.test(document.body.innerText || '')`); err != nil {
		return r.describeState(ctx, "settings page did not show the API Keys panel")
	}

	// If a key already exists the panel lists a "New Key" button; clicking it
	// generates an additional key, which is what we want (fresh, readable).
	if err := r.clickText(ctx, `^(New Key|Create Key|Generate Key|Create New Key)$`); err != nil {
		btn, _ := r.b.EvalString(ctx, `return JSON.stringify(
			[...document.querySelectorAll('button')]
				.map(b => (b.innerText || '').trim()).filter(Boolean).slice(0, 15))`)
		return fmt.Errorf("no create-key button: %w (buttons=%s)", err, btn)
	}

	// Read the one-time value as soon as it renders.
	if err := r.b.WaitFor(ctx, "new api key value", `
		(() => {
			const el = document.querySelector('#new-api-key-value');
			return !!(el && (el.innerText || '').trim().length >= 20);
		})()`); err != nil {
		return r.describeState(ctx, "api key was not displayed after clicking New Key")
	}

	key, err := r.b.EvalString(ctx, `
		const el = document.querySelector('#new-api-key-value');
		return el ? (el.innerText || '').trim() : '';`)
	if err != nil {
		return fmt.Errorf("read api key: %w", err)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("api key element was empty")
	}
	r.apiKey = key
	r.logf("   api key → %s…%s (%d chars)", prefix(key, 10), suffix(key, 4), len(key))
	return nil
}

// prefix returns at most n leading characters.
func prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// suffix returns at most n trailing characters.
func suffix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// Demo handles the "Try AgentPhone live" screen: skip, or ask for a call-in.
func (r *Runner) stepDemo(ctx context.Context) error {
	onDemo := `/(Try AgentPhone live|Your number is live)/i.test(document.body.innerText)`
	ok, err := r.b.EvalBool(ctx, "return "+onDemo)
	if err != nil {
		return err
	}
	if !ok {
		r.logf("   demo screen not shown")
		return nil
	}

	if r.opts.Demo == "call_in" {
		if err := r.clickText(ctx, `^I'll call in$`); err == nil {
			r.logf("   requested a demo call-in")
			return r.b.WaitFor(ctx, "demo call placed", `
				[...document.querySelectorAll('button, div')].some(b=>/Get a number to dial on your own time/i.test(b.innerText))`)
		}
		r.logf("   call-in not available; falling back to skip")
	}

	// Skip: the SPA marks onboarding complete and routes to /dashboard.
	if err := r.clickText(ctx, `^(Skip|Skip for now|Maybe later|Continue to dashboard)$`); err != nil {
		r.logf("   no skip button; navigating to the dashboard directly")
		if navErr := r.b.Navigate(ctx, strings.TrimRight(r.opts.SiteBase, "/")+"/dashboard"); navErr != nil {
			return fmt.Errorf("skip demo: %w", navErr)
		}
	}
	if _, err := r.b.WaitURL(ctx, "/dashboard"); err != nil {
		return fmt.Errorf("dashboard not reached: %w", err)
	}
	return nil
}

// describeState captures what the page actually shows when a step cannot find
// its target, so a failure explains itself without re-running the browser.
func (r *Runner) describeState(ctx context.Context, what string) error {
	href, _ := r.b.CurrentURL(ctx)
	detail, _ := r.b.EvalString(ctx, `return (() => {
		const inputs = [...document.querySelectorAll('input')]
			.map(i => (i.type || '') + '#' + (i.id || '') + '[' + (i.name || '') + ']');
		const btns = [...document.querySelectorAll('button')]
			.map(b => (b.innerText || '').trim()).filter(Boolean).slice(0, 8);
		const text = (document.body.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 160);
		return JSON.stringify({ inputs, buttons: btns, text });
	})()`)
	return fmt.Errorf("%s (url=%s) state=%s", what, href, detail)
}

// truncate shortens diagnostic strings for logging.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
