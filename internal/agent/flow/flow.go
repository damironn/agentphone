// Package flow drives the AgentPhone "continue with Google" signup on a remote
// browser.
//
// The flow is expressed as explicit named steps over a small browser interface,
// so each stage is testable in isolation and the runner can report exactly
// where an account stopped.
package flow

import (
	"context"
	"time"
)

// Browser is the surface the flow needs. *cdp.Page satisfies it.
type Browser interface {
	Navigate(ctx context.Context, url string) error
	WaitDocumentReady(ctx context.Context) error
	EvalString(ctx context.Context, expr string) (string, error)
	EvalBool(ctx context.Context, expr string) (bool, error)
	WaitURL(ctx context.Context, substr string) (string, error)
	WaitFor(ctx context.Context, label, predicate string) error
	CurrentURL(ctx context.Context) (string, error)
	Title(ctx context.Context) (string, error)
}

// Options configures one run of the flow.
type Options struct {
	APIBase    string
	SiteBase   string
	TargetPath string
	Email      string
	Password   string
	Country    string // US | CA
	AreaCode   string
	Demo       string // skip | call_in
	// StepTimeout bounds any single interactive step.
	StepTimeout time.Duration
	// PollInterval is the pause between checks inside a step.
	PollInterval time.Duration
	// Answers is the randomized onboarding selection.
	Answers OnboardingAnswers
	// AllowNoNumber treats a run with no purchased number as success. Off by
	// default: "done" should mean the account really got a number.
	AllowNoNumber bool
	// CreateAPIKey generates a fresh API key in Settings after the number is
	// provisioned. The key is shown once, so it is read straight from the page.
	CreateAPIKey bool
}

// OnboardingAnswers is re-exported so callers configure the flow without
// importing config directly.
type OnboardingAnswers = configAnswers

// Step identifies one stage of the flow; it doubles as the failure point
// recorded in results.
type Step string

// Flow stages, in order.
const (
	StepLanding      Step = "landing"
	StepGoogleAuth   Step = "google_auth"
	StepEmail        Step = "google_email"
	StepPassword     Step = "google_password"
	StepConsent      Step = "google_consent"
	StepCallback     Step = "oauth_callback"
	StepOnboarding   Step = "onboarding_form"
	StepProvisioning Step = "number_provisioning"
	StepDemo         Step = "demo_screen"
	StepAPIKey       Step = "api_key"
	StepDone         Step = "done"
)

// Result is the outcome of a flow run.
type Result struct {
	OK          bool      `json:"ok"`
	Step        Step      `json:"step"`
	Error       string    `json:"error,omitempty"`
	FinalURL    string    `json:"finalUrl,omitempty"`
	PhoneNumber string    `json:"phoneNumber,omitempty"`
	APIKey      string    `json:"apiKey,omitempty"`
	AgentID     string    `json:"agentId,omitempty"`
	NumberID    string    `json:"numberId,omitempty"`
	Country     string    `json:"country,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	EndedAt     time.Time `json:"endedAt"`
}
