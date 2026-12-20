package flow

import "github.com/damironn/agentphone/internal/config"

// configAnswers aliases config.OnboardingAnswers so the flow package does not
// force callers to import config.
type configAnswers = config.OnboardingAnswers

// configOption builds an onboarding option for tests and callers overriding
// the random selection.
func configOption(value, label string) config.OnboardingOption {
	return config.OnboardingOption{Value: value, Label: label}
}
