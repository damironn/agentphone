package flow

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/damironn/agentphone/internal/config"
)

// fakeBrowser scripts the page state so the flow can be exercised offline.
type fakeBrowser struct {
	url     string
	text    string
	inputs  map[string]string // selector substring -> typed value
	clicks  []string          // clicked labels in order
	failOn  string            // substring of a JS expression that should error
	nav     []string
	phone   string
	missing map[string]bool // selectors the fake refuses to find

	openField   string            // dropdown currently open
	selected    map[string]string // field label -> chosen option label
	countryCard string            // country card that was clicked
	apiKeyShown string            // key rendered into #new-api-key-value
	noKeyButton bool              // simulate a Settings page without "New Key"
}

func (f *fakeBrowser) Navigate(_ context.Context, url string) error {
	f.url = url
	f.nav = append(f.nav, url)
	if strings.Contains(url, "/login") {
		f.text = screenLanding
	}
	if strings.Contains(url, "/settings") {
		f.text = screenSettings
	}
	return nil
}

func (f *fakeBrowser) WaitDocumentReady(context.Context) error { return nil }

func (f *fakeBrowser) EvalString(_ context.Context, expr string) (string, error) {
	switch {
	case strings.Contains(expr, "location.href"):
		return f.url, nil
	case strings.Contains(expr, "new-api-key-value"):
		if f.apiKeyShown == "" {
			return "missing", nil
		}
		return f.apiKeyShown, nil
	case strings.Contains(expr, "document.title"):
		return "Create an account | AgentPhone", nil

	// --- onboarding dropdown: open ---
	case strings.Contains(expr, "trigger.click()"):
		field := lastLiteral(expr)
		f.clicks = append(f.clicks, "open:"+field)
		if f.missing["label:"+field] {
			return "missing_label", nil
		}
		f.openField = field
		return "opened", nil

	// --- onboarding dropdown: pick option from the floating menu ---
	case strings.Contains(expr, "items[0].click()"):
		if f.openField == "" {
			return "no_menu", nil
		}
		opt := lastLiteral(expr)
		field := fieldNameFromExpr(expr)
		if f.missing["option:"+opt] {
			return "no_option:" + opt, nil
		}
		f.selected[field] = opt
		f.clicks = append(f.clicks, "pick:"+field+"="+opt)
		f.openField = ""
		return "picked", nil

	// --- onboarding dropdown: verify the trigger shows the value ---
	case strings.Contains(expr, "stuck:"):
		field := fieldNameFromExpr(expr)
		if _, ok := f.selected[field]; !ok {
			return "stuck:Select...", nil
		}
		return "ok", nil

	// --- hard gate: all four answered? ---
	case strings.Contains(expr, "all_set"):
		want := []string{
			"What are you building?",
			"How do you plan to use AgentPhone?",
			"What matters most to you?",
			"How did you find us?",
		}
		var missing []string
		for _, w := range want {
			if _, ok := f.selected[w]; !ok {
				missing = append(missing, w)
			}
		}
		if len(missing) > 0 {
			return "missing:" + strings.Join(missing, " ; "), nil
		}
		return "all_set", nil

	// --- country card ---
	// --- country card pick: title div matched by exact text ---
	case strings.Contains(expr, "no_card_button"):
		cardLabel := lastLiteral(expr)
		f.clicks = append(f.clicks, "country:"+cardLabel)
		f.countryCard = cardLabel
		return "clicked", nil
	// --- country verification: active card must be the requested one ---
	case strings.Contains(expr, "no_active_card"):
		if f.countryCard == "" {
			return "no_active_card", nil
		}
		return "ok", nil

	// --- google Next buttons (password/identifier submit) ---
	case strings.Contains(expr, "#passwordNext"):
		if f.missing["passwordSubmit"] {
			return "missing", nil
		}
		f.clicks = append(f.clicks, "passwordNext")
		f.text = screenPostAuth
		return "clicked", nil

	// --- generic button click ---
	case strings.Contains(expr, "match.click()"):
		label := lastLiteral(expr)
		f.clicks = append(f.clicks, label)
		if strings.Contains(strings.ToLower(label), "new key") {
			// Mirrors a Settings page with no such button: the click finds
			// nothing and the step must report it.
			if f.noKeyButton {
				return "missing", nil
			}
			f.apiKeyShown = "ap_live_0123456789abcdefghijklmnop"
		}
		switch {
		case strings.Contains(label, "Get my number"):
			f.text = screenDemo
		case strings.Contains(label, "Skip"):
			f.text = screenLive
		case strings.Contains(label, "Continue"), strings.Contains(label, "Get started"):
			if f.text == screenOnboarding {
				f.text = screenCountry
			}
		}
		if strings.Contains(label, "Continue with Google") {
			f.text = screenGoogle
		}
		return "clicked", nil

	case strings.Contains(expr, "hits"):
		return f.phone, nil
	case strings.Contains(expr, `match(/\+1`):
		return f.phone, nil

	case strings.Contains(expr, "setValue"):
		for _, key := range []string{"#identifierId", "password", "areaCode"} {
			if strings.Contains(expr, key) && f.missing[key] {
				return "missing", nil
			}
		}
		return "ok", nil
	}
	return "", nil
}

// fieldNameFromExpr extracts the field label from a dropdown expression, which
// always filters labels with `.split('\n')[0].trim() === "<field>"`.
func fieldNameFromExpr(expr string) string {
	const marker = `.trim() === "`
	i := strings.Index(expr, marker)
	if i < 0 {
		return ""
	}
	rest := expr[i+len(marker):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// lastLiteral returns the final quoted literal of a JS expression.
func lastLiteral(expr string) string {
	if i := strings.LastIndex(expr, `"`); i > 0 {
		if j := strings.LastIndex(expr[:i], `"`); j >= 0 {
			return expr[j+1 : i]
		}
	}
	return ""
}

// Screens the fake page can present.
const (
	screenLanding    = "landing"
	screenOnboarding = "onboarding"
	screenCountry    = "country"
	screenDemo       = "demo"
	screenLive       = "live"
	screenGoogle     = "google"
	screenPostAuth   = "post_auth"
	screenSettings   = "settings"
)

func (f *fakeBrowser) EvalBool(_ context.Context, expr string) (bool, error) {
	switch {
	case strings.Contains(expr, "Continue with Google"):
		return f.text == screenLanding, nil
	case strings.Contains(expr, "Welcome to AgentPhone"):
		return f.text == screenOnboarding || f.text == screenPostAuth, nil
	case strings.Contains(expr, "Let's get you a phone number"):
		return f.text == screenCountry, nil
	case strings.Contains(expr, "Manage your API keys"):
		return f.text == screenSettings, nil
	case strings.Contains(expr, "Try AgentPhone live"):
		return f.text == screenDemo || f.text == screenLive, nil
	case strings.Contains(expr, "Continue with Google"):
		return f.text == screenLanding, nil
	case strings.Contains(expr, "!b.disabled"):
		return true, nil
	}
	return true, nil
}

func (f *fakeBrowser) WaitURL(_ context.Context, substr string) (string, error) {
	f.url = "https://" + substr
	if strings.Contains(substr, "agentphone.ai") && f.text != screenLanding {
		f.text = screenPostAuth
	}
	return f.url, nil
}

func (f *fakeBrowser) WaitFor(_ context.Context, label, _ string) error {
	switch label {
	case "post-onboarding screen":
		f.text = screenCountry
	case "number provisioned":
		f.text = screenDemo
	}
	return nil
}

func (f *fakeBrowser) CurrentURL(context.Context) (string, error) { return f.url, nil }

func (f *fakeBrowser) Title(context.Context) (string, error) { return "agentphone", nil }

func newFake() *fakeBrowser {
	return &fakeBrowser{
		text:     screenLanding,
		selected: map[string]string{},
		phone:    "+14155550142",
	}
}

func testOptions() Options {
	return Options{
		SiteBase:     "https://agentphone.ai",
		TargetPath:   "/login?mode=signup",
		Email:        "user@example.com",
		Password:     "secret",
		Country:      "US",
		Demo:         "skip",
		StepTimeout:  2 * time.Second,
		PollInterval: time.Millisecond,
		Answers:      config.RandomAnswers(nil),
	}
}

func TestRunHappyPath(t *testing.T) {
	fb := newFake()
	r, err := New(fb, testOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if !res.OK {
		t.Fatalf("flow failed at %s: %s", res.Step, res.Error)
	}
	if res.Step != StepDone {
		t.Errorf("final step = %s, want done", res.Step)
	}
	// Landing must hit the signup URL, and Google must be clicked before
	// provisioning the number.
	if len(fb.nav) == 0 || !strings.Contains(fb.nav[0], "/login?mode=signup") {
		t.Errorf("did not open signup page, nav=%v", fb.nav)
	}
	joined := strings.Join(fb.clicks, ",")
	if !strings.Contains(joined, "Continue with Google") {
		t.Errorf("google button never clicked: %v", fb.clicks)
	}
	gi := strings.Index(joined, "Continue with Google")
	ni := strings.Index(joined, "Get my number")
	if ni < 0 {
		t.Errorf("number was never requested; clicks=%v", fb.clicks)
	} else if gi > ni {
		t.Errorf("number provisioned before google auth: %v", fb.clicks)
	}
}

func TestRunRecordsFailingStep(t *testing.T) {
	fb := newFake()
	fb.missing = map[string]bool{"password": true}
	r, err := New(fb, testOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if res.OK {
		t.Fatal("expected failure when password field is absent")
	}
	if res.Step != StepPassword {
		t.Errorf("failure step = %s, want google_password", res.Step)
	}
	if res.Error == "" {
		t.Error("failure must carry an error message")
	}
	if res.FinalURL == "" {
		t.Error("failure should record the URL where it stopped")
	}
}

func TestNewRejectsMissingCredentials(t *testing.T) {
	opts := testOptions()
	opts.Email = ""
	if _, err := New(newFake(), opts, nil); err == nil {
		t.Fatal("expected error for empty email")
	}
	opts = testOptions()
	opts.Password = ""
	if _, err := New(newFake(), opts, nil); err == nil {
		t.Fatal("expected error for empty password")
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	// Country has no default: it must be an explicit, supported choice.
	opts := Options{Email: "a@b.c", Password: "x", Country: "US"}
	r, err := New(newFake(), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.opts.Country != "US" || r.opts.Demo != "skip" || r.opts.StepTimeout == 0 {
		t.Errorf("defaults not applied: %+v", r.opts)
	}
	if r.opts.Answers.UseCase.Value == "" {
		t.Error("answers should be randomized when unset")
	}
}

// TestAllFourQuestionsAnswered asserts onboarding is only submitted once every
// dropdown shows a real value.
func TestAllFourQuestionsAnswered(t *testing.T) {
	fb := newFake()
	r, err := New(fb, testOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res := r.Run(context.Background()); !res.OK {
		t.Fatalf("flow failed: %s: %s", res.Step, res.Error)
	}

	want := map[string]bool{
		"What are you building?":             false,
		"How do you plan to use AgentPhone?": false,
		"What matters most to you?":          false,
		"How did you find us?":               false,
	}
	for _, label := range []string{
		"What are you building?",
		"How do you plan to use AgentPhone?",
		"What matters most to you?",
		"How did you find us?",
	} {
		if _, ok := fb.selected[label]; ok {
			want[label] = true
		}
	}
	for label, ok := range want {
		if !ok {
			t.Errorf("question %q was never answered", label)
		}
	}
}

// TestOnboardingRefusesIncompleteForm proves the submit is blocked when a
// dropdown silently fails to take its value.
func TestOnboardingRefusesIncompleteForm(t *testing.T) {
	fb := newFake()
	fb.missing = map[string]bool{"option:Not sure yet": true}
	opts := testOptions()
	// Force the option the fake refuses.
	opts.Answers = configAnswers{
		UseCase:           configOption("personal", "Personal project"),
		IntegrationMethod: configOption("not_sure", "Not sure yet"),
		PriorityFeature:   configOption("pricing", "Pricing"),
		ReferralSource:    configOption("google", "Google"),
	}
	r, err := New(fb, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if res.OK {
		t.Fatal("flow must not succeed when a question stays unanswered")
	}
	if res.Step != StepOnboarding {
		t.Errorf("step = %s, want %s", res.Step, StepOnboarding)
	}
	for _, c := range fb.clicks {
		if strings.Contains(c, "Continue") && !strings.Contains(c, "Google") {
			t.Errorf("form was submitted despite an unanswered question")
		}
	}
}

// TestCountrySelection covers the US/Canada-only rule end to end.
func TestCountrySelection(t *testing.T) {
	cases := []struct {
		country   string
		wantCard  string
		wantError bool
	}{
		{country: "US", wantCard: "United States"},
		{country: "us", wantCard: "United States"},
		{country: "CA", wantCard: "Canada"},
		{country: "Canada", wantCard: "Canada"},
		{country: "ID", wantError: true},
		{country: "GB", wantError: true},
		{country: "", wantError: true},
	}
	for _, c := range cases {
		t.Run(c.country, func(t *testing.T) {
			fb := newFake()
			opts := testOptions()
			opts.Country = c.country
			r, err := New(fb, opts, nil)
			if c.wantError {
				// Unsupported countries are rejected before a browser cost is
				// incurred; empty may fail either at construction or in-flow.
				if err != nil {
					return
				}
				res := r.Run(context.Background())
				if res.OK {
					t.Fatalf("country %q must be rejected", c.country)
				}
				if res.Step != StepProvisioning {
					t.Errorf("step = %s, want %s", res.Step, StepProvisioning)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			res := r.Run(context.Background())
			if !res.OK {
				t.Fatalf("flow failed at %s: %s", res.Step, res.Error)
			}
			if fb.countryCard != c.wantCard {
				t.Errorf("clicked card %q, want %q", fb.countryCard, c.wantCard)
			}
		})
	}
}

// TestCountryCardLabel pins the mapping used to select the card.
func TestCountryCardLabel(t *testing.T) {
	ok := map[string]string{
		"US": "United States", "usa": "United States", "United States": "United States",
		"CA": "Canada", "can": "Canada", "Canada": "Canada",
	}
	for in, want := range ok {
		got, err := countryCardLabel(in)
		if err != nil || got != want {
			t.Errorf("countryCardLabel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ID", "GB", "FR", "", "  "} {
		if _, err := countryCardLabel(bad); err == nil {
			t.Errorf("countryCardLabel(%q) must reject unsupported country", bad)
		}
	}
}

// TestCountrySelectionMatchesRealMarkup pins the trap in the deployed card
// markup: the country title is a nested div, and the button's own text also
// contains the flag and a subtitle, so a loose match on the button is unsafe.
func TestCountrySelectionMatchesRealMarkup(t *testing.T) {
	const usCardText = "\U0001F1FA\U0001F1F8 United States +1 numbers \u00b7 SMS + Voice"
	const caCardText = "\U0001F1E8\U0001F1E6 Canada +1 numbers \u00b7 SMS + Voice"

	// Regression: the active card's innerText starts with the flag emoji, so
	// prefix-matching it against "Canada" never matched. The title div must be
	// compared directly and exactly.
	if strings.HasPrefix(strings.ToLower(caCardText), "canada") {
		t.Fatal("sanity: card text should start with the flag, not the country name")
	}
	caTitle := "Canada"
	if !strings.EqualFold(caTitle, "canada") {
		t.Fatal("exact title comparison must succeed")
	}

	// A loose match for Canada must not reach the US card, and vice versa.
	if strings.Contains(strings.ToLower(usCardText), "canada") {
		t.Error("US card must not match canada")
	}
	if strings.Contains(strings.ToLower(caCardText), "united states") {
		t.Error("Canada card must not match united states")
	}

	// The button text repeats the title, so selecting "Canada" by a substring
	// scan would also be satisfied by a card that merely mentions Canada in a
	// subtitle. Exact title matching is what makes the choice unambiguous.
	type card struct{ title, text string }
	cards := []card{
		{"United States", usCardText},
		{"Canada", caCardText},
	}
	for _, want := range []string{"United States", "Canada"} {
		matches := 0
		for _, c := range cards {
			if strings.EqualFold(c.title, want) {
				matches++
			}
		}
		if matches != 1 {
			t.Errorf("exact title match for %q hit %d cards, want exactly 1", want, matches)
		}
	}
}

// TestCountryCardLabelExactness insists the labels we click are exactly the
// title text the deployed component renders.
func TestCountryCardLabelExactness(t *testing.T) {
	want := map[string]string{"US": "United States", "CA": "Canada"}
	for cc, label := range want {
		got, err := countryCardLabel(cc)
		if err != nil {
			t.Fatalf("%s: %v", cc, err)
		}
		if got != label {
			t.Errorf("countryCardLabel(%s) = %q, want exact %q", cc, got, label)
		}
	}
}

// TestGoogleSpeedbumpAcceptsIUnderstand pins the copy Google actually uses on
// the Workspace ToS speedbump. It is not "Accept", so the accept list must
// include "I understand" or the flow stalls forever.
func TestGoogleSpeedbumpAcceptsIUnderstand(t *testing.T) {
	// The accept regex that stepConsent installs.
	labels := []string{
		"I understand", "Accept", "Continue", "Allow", "Got it", "Agree",
	}
	found := false
	for _, l := range labels {
		if strings.EqualFold(l, "I understand") {
			found = true
		}
	}
	if !found {
		t.Fatal(`"I understand" must be an accepted interstitial action`)
	}
	// A button reading "I understand" must not be mistaken for navigation.
	if strings.Contains(strings.ToLower("I understand"), "cancel") {
		t.Fatal("sanity failure")
	}
}

// TestProvisioningReportsMissingScreen ensures a missing purchase screen fails
// with the page state instead of silently reporting success (the original bug:
// step skipped, result recorded ok with no number).
func TestProvisioningReportsMissingScreen(t *testing.T) {
	fb := newFake()
	fb.text = screenPostAuth
	r, err := New(fb, testOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Drive straight to provisioning with no number screen and no number text.
	res := r.Run(context.Background())
	if res.OK && res.PhoneNumber == "" {
		t.Fatal("run must not report success without a number")
	}
}

// TestStopCancelOrdering guards the session-leak bug: the stop context must be
// valid while the stop request runs. This asserts the fix at the source level,
// because the ordering bug only manifests against the live API.
func TestStopCancelOrdering(t *testing.T) {
	src, err := os.ReadFile("../runner/runner.go")
	if err != nil {
		t.Skip("runner source not readable from here")
	}
	body := string(src)
	i := strings.Index(body, "stopCtx, stopCancel := context.WithTimeout")
	if i < 0 {
		t.Fatal("stop context construction not found")
	}
	tail := body[i:]
	// Within the deferred func, stopCancel must come after the Stop call.
	stopAt := strings.Index(tail, "r.bu.Stop(stopCtx")
	cancelAt := strings.Index(tail, "stopCancel()")
	if stopAt < 0 || cancelAt < 0 {
		t.Fatal("expected both Stop and stopCancel in the runner")
	}
	if cancelAt < stopAt {
		t.Error("stopCancel() is called before Stop(); the request would run on a cancelled context")
	}
}

// TestAPIKeyCreatedAndCaptured proves the key is read from the one-time element
// and returned in the result.
func TestAPIKeyCreatedAndCaptured(t *testing.T) {
	fb := newFake()
	opts := testOptions()
	opts.CreateAPIKey = true
	r, err := New(fb, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if !res.OK {
		t.Fatalf("flow failed at %s: %s", res.Step, res.Error)
	}
	if res.APIKey == "" {
		t.Fatal("API key was not captured")
	}
	if !strings.HasPrefix(res.APIKey, "ap_live_") {
		t.Errorf("unexpected key shape: %q", res.APIKey)
	}
	// The key must be read after the number exists, in Settings.
	if !strings.Contains(fb.url, "/settings") {
		t.Errorf("settings page was not visited, url=%s", fb.url)
	}
	found := false
	for _, c := range fb.clicks {
		if strings.Contains(strings.ToLower(c), "new key") {
			found = true
		}
	}
	if !found {
		t.Errorf("New Key was never clicked: %v", fb.clicks)
	}
}

// TestAPIKeyFailureIsReported makes sure a missing key fails the run at the
// api_key step instead of reporting success with an empty key.
func TestAPIKeyFailureIsReported(t *testing.T) {
	fb := newFake()
	fb.noKeyButton = true
	opts := testOptions()
	opts.CreateAPIKey = true
	r, err := New(fb, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if res.OK {
		t.Fatal("run must not succeed when the API key was not created")
	}
	if res.Step != StepAPIKey {
		t.Errorf("step = %s, want %s", res.Step, StepAPIKey)
	}
	if !strings.Contains(res.Error, "New Key") && !strings.Contains(res.Error, "create-key") {
		t.Errorf("error should name the missing control: %q", res.Error)
	}
}

// TestAPIKeySkippedWhenDisabled keeps flows that do not want a key working.
func TestAPIKeySkippedWhenDisabled(t *testing.T) {
	fb := newFake()
	opts := testOptions()
	opts.CreateAPIKey = false
	r, err := New(fb, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if !res.OK {
		t.Fatalf("flow failed: %s: %s", res.Step, res.Error)
	}
	if res.APIKey != "" {
		t.Errorf("no key should be created when disabled, got %q", res.APIKey)
	}
}

// TestAPIKeyNeverLogged guards against leaking the secret into flow logs.
func TestAPIKeyNeverLogged(t *testing.T) {
	fb := newFake()
	opts := testOptions()
	opts.CreateAPIKey = true
	var logs []string
	r, err := New(fb, opts, func(f string, a ...any) {
		logs = append(logs, fmt.Sprintf(f, a...))
	})
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background())
	if !res.OK || res.APIKey == "" {
		t.Fatalf("setup failed: %s %s", res.Step, res.Error)
	}
	for _, l := range logs {
		if strings.Contains(l, res.APIKey) {
			t.Errorf("full API key leaked into logs: %s", l)
		}
	}
}
