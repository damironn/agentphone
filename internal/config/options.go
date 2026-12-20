package config

import "math/rand"

// OnboardingOption is one selectable answer on the AgentPhone onboarding form.
type OnboardingOption struct {
	Value string // API value, e.g. "personal"
	Label string // visible UI label, e.g. "Personal project"
}

// The four onboarding dropdowns, mirrored from the AgentPhone web client so the
// driver and the API agree on values.
var (
	// UseCaseOptions answers "What are you building?".
	UseCaseOptions = []OnboardingOption{
		{"customer_support", "Customer support"},
		{"appointment_booking", "Appointment booking"},
		{"outbound_sales", "Outbound sales"},
		{"notifications", "Notifications & alerts"},
		{"personal", "Personal project"},
		{"other", "Something else"},
	}
	// IntegrationMethodOptions answers "How do you plan to use AgentPhone?".
	IntegrationMethodOptions = []OnboardingOption{
		{"mcp", "MCP integration"},
		{"sdk_api", "SDK / API"},
		{"skills", "Skills (no code)"},
		{"not_sure", "Not sure yet"},
	}
	// PriorityFeatureOptions answers "What matters most to you?".
	PriorityFeatureOptions = []OnboardingOption{
		{"low_latency", "Low latency"},
		{"easy_setup", "Easy setup"},
		{"voice_quality", "Voice quality"},
		{"pricing", "Pricing"},
		{"sms_and_voice", "SMS + Voice together"},
		{"imessage", "iMessage"},
		{"other", "Other"},
	}
	// ReferralSourceOptions answers "How did you find us?".
	ReferralSourceOptions = []OnboardingOption{
		{"twitter", "X"},
		{"github", "GitHub"},
		{"linkedin", "LinkedIn"},
		{"reddit", "Reddit"},
		{"google", "Google"},
		{"ai", "AI"},
		{"yc", "Y Combinator"},
		{"friend", "Friend / colleague"},
		{"other", "Other"},
	}
)

// OnboardingAnswers is a randomized-but-valid set of onboarding answers.
// "other" is excluded because it requires free text the API accepts only with a
// companion field, which keeps the flow deterministic.
type OnboardingAnswers struct {
	UseCase           OnboardingOption
	IntegrationMethod OnboardingOption
	PriorityFeature   OnboardingOption
	ReferralSource    OnboardingOption
}

// Payload renders the answers into the PATCH /auth/profile body shape the web
// client sends.
func (a OnboardingAnswers) Payload() map[string]string {
	return map[string]string{
		"useCase":           a.UseCase.Value,
		"integrationMethod": a.IntegrationMethod.Value,
		"priorityFeature":   a.PriorityFeature.Value,
		"referralSource":    a.ReferralSource.Value,
	}
}

// RandomAnswers picks one option per question, avoiding "other".
func RandomAnswers(r *rand.Rand) OnboardingAnswers {
	if r == nil {
		r = rand.New(rand.NewSource(1))
	}
	return OnboardingAnswers{
		UseCase:           pick(r, UseCaseOptions),
		IntegrationMethod: pick(r, IntegrationMethodOptions),
		PriorityFeature:   pick(r, PriorityFeatureOptions),
		ReferralSource:    pick(r, ReferralSourceOptions),
	}
}

func pick(r *rand.Rand, opts []OnboardingOption) OnboardingOption {
	cand := make([]OnboardingOption, 0, len(opts))
	for _, o := range opts {
		if o.Value != "other" {
			cand = append(cand, o)
		}
	}
	return cand[r.Intn(len(cand))]
}
