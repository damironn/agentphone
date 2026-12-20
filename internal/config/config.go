// Package config loads runtime configuration from the environment.
//
// Every value has a usable default so `agentphone doctor` runs on a clean
// checkout; secrets (browser-use key, account list) must be supplied explicitly.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the fully resolved runtime configuration.
type Config struct {
	// BrowserUse is the Browser Use platform (browser provisioning).
	BrowserUse BrowserUse
	// Flow controls how the AgentPhone signup is driven.
	Flow Flow
	// Runner controls concurrency and output.
	Runner Runner
}

// BrowserUse holds browser-use API settings.
type BrowserUse struct {
	APIKey       string
	BaseURL      string
	ProxyCountry string
	// ProxyPool is the rotation list, e.g. ["us","ca","uk","id","de","nl"].
	ProxyPool []string
	// ProxyRotate picks a different pool entry per account.
	ProxyRotate     bool
	TimeoutMin      int
	SolveCaptchas   bool
	EnableRecording bool
	ScreenWidth     int
	ScreenHeight    int
}

// Flow holds AgentPhone targeting settings.
type Flow struct {
	APIBase      string
	SiteBase     string
	TargetPath   string // e.g. "/login?mode=signup"
	Country      string // "US" | "CA"
	AreaCode     string // optional, US only
	StepTimeout  time.Duration
	PollInterval time.Duration
	// Demo decides what happens on the "Try AgentPhone live" screen when a
	// number was provisioned. See DemoMode.
	Demo DemoMode
	// HeadlessOnboarding skips the demo screen by navigating straight to the
	// dashboard, which the SPA treats as onboarding-complete.
	HeadlessOnboarding bool
	// CreateAPIKey generates an API key in Settings once the number exists.
	CreateAPIKey bool
	// AllowNoNumber lets a run succeed without a purchased number.
	AllowNoNumber bool
}

// Runner holds concurrency/output settings.
type Runner struct {
	Workers  int
	Accounts string // path to email|password file
	OutDir   string
	Resume   bool
	DryRun   bool
}

// Load resolves configuration from .env (if present) and the environment.
//
// Precedence: CLI flags > real environment > .env > defaults. Loading .env here
// keeps every entry point (run, doctor, messages) consistent.
func Load() (*Config, error) {
	if path := os.Getenv("AP_ENV_FILE"); path != "" {
		if err := LoadDotEnv(path); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
	} else if err := LoadDotEnv(".env"); err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}

	wk, err := strconv.Atoi(env("AP_WORKERS", "2"))
	if err != nil || wk < 1 {
		return nil, fmt.Errorf("AP_WORKERS must be a positive integer")
	}
	return &Config{
		BrowserUse: BrowserUse{
			APIKey:          env("BROWSER_USE_API_KEY", ""),
			BaseURL:         env("BROWSER_USE_BASE_URL", "https://api.browser-use.com/api/v4"),
			ProxyCountry:    env("BU_PROXY_COUNTRY", "us"),
			ProxyPool:       mustPool(env("BU_PROXY_POOL", "")),
			ProxyRotate:     envBool("BU_PROXY_ROTATE", true),
			TimeoutMin:      envInt("BU_TIMEOUT_MIN", 60),
			SolveCaptchas:   envBool("BU_SOLVE_CAPTCHAS", true),
			EnableRecording: envBool("BU_RECORDING", false),
			ScreenWidth:     envInt("BU_SCREEN_WIDTH", 1440),
			ScreenHeight:    envInt("BU_SCREEN_HEIGHT", 900),
		},
		Flow: Flow{
			APIBase:            env("AGENTPHONE_API_BASE", "https://api.agentphone.ai"),
			SiteBase:           env("AGENTPHONE_SITE_BASE", "https://agentphone.ai"),
			TargetPath:         env("AGENTPHONE_TARGET_PATH", "/login?mode=signup"),
			Country:            strings.ToUpper(env("AGENTPHONE_COUNTRY", "US")),
			AreaCode:           env("AGENTPHONE_AREA_CODE", ""),
			StepTimeout:        envDur("AP_STEP_TIMEOUT", 45*time.Second),
			PollInterval:       envDur("AP_POLL_INTERVAL", 2*time.Second),
			Demo:               ParseDemoMode(env("AGENTPHONE_DEMO", string(DemoSkip))),
			HeadlessOnboarding: envBool("AGENTPHONE_HEADLESS_ONBOARDING", false),
			CreateAPIKey:       envBool("AGENTPHONE_API_KEY", true),
			AllowNoNumber:      envBool("AGENTPHONE_ALLOW_NO_NUMBER", false),
		},
		Runner: Runner{
			Workers:  wk,
			Accounts: env("AP_ACCOUNTS", "accounts.txt"),
			OutDir:   env("AP_OUT_DIR", "out"),
			Resume:   envBool("AP_RESUME", true),
			DryRun:   envBool("AP_DRY_RUN", false),
		},
	}, nil
}

// Validate reports configuration problems that would fail mid-run.
func (c *Config) Validate() error {
	if invalidPool != nil {
		return fmt.Errorf("BU_PROXY_POOL: %w", invalidPool)
	}
	if c.BrowserUse.APIKey == "" {
		return fmt.Errorf("BROWSER_USE_API_KEY is required")
	}
	if c.Flow.Country != "US" && c.Flow.Country != "CA" {
		return fmt.Errorf("AGENTPHONE_COUNTRY must be US or CA, got %q", c.Flow.Country)
	}
	if c.BrowserUse.TimeoutMin < 1 || c.BrowserUse.TimeoutMin > 240 {
		return fmt.Errorf("BU_TIMEOUT_MIN must be within 1..240 (session cap), got %d", c.BrowserUse.TimeoutMin)
	}
	if _, err := NormalizeProxyCountry(c.BrowserUse.ProxyCountry); err != nil {
		return fmt.Errorf("BU_PROXY_COUNTRY: %w", err)
	}
	return nil
}

// DemoMode selects the action on the "Try AgentPhone live" screen.
type DemoMode string

const (
	// DemoSkip navigates to the dashboard without dialing (skip).
	DemoSkip DemoMode = "skip"
	// DemoCallIn asks AgentPhone to call the provisioned number ("I'll call in").
	DemoCallIn DemoMode = "call_in"
)

// ParseDemoMode maps a string to a DemoMode, defaulting to skip.
func ParseDemoMode(s string) DemoMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "call_in", "callin", "call-in":
		return DemoCallIn
	default:
		return DemoSkip
	}
}

// LoadAccounts reads "email|password" lines, skipping blanks and comments.
// Separators: '|' preferred, also accepts tab.
func LoadAccounts(path string) ([]Account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []Account
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		sep := "|"
		if strings.Contains(raw, "\t") && !strings.Contains(raw, "|") {
			sep = "\t"
		}
		parts := strings.SplitN(raw, sep, 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("%s:%d: expected email|password", path, line)
		}
		email := strings.TrimSpace(parts[0])
		pass := strings.TrimSpace(parts[1])
		if email == "" || pass == "" {
			return nil, fmt.Errorf("%s:%d: empty email or password", path, line)
		}
		out = append(out, Account{Email: email, Password: pass, Line: line})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no accounts found", path)
	}
	return out, nil
}

// Account is one Gmail/GSuite login credential pair.
type Account struct {
	Email    string
	Password string
	Line     int
}

// Key is a stable, filesystem-safe identifier for the account.
func (a Account) Key() string { return Slugify(a.Email) }

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok {
		return strings.TrimSpace(v)
	}
	return def
}

func envInt(k string, def int) int {
	if v, ok := os.LookupEnv(k); ok {
		if s := strings.TrimSpace(v); s != "" {
			if n, err := strconv.Atoi(s); err == nil {
				return n
			}
		}
	}
	return def
}

func envBool(k string, def bool) bool {
	if v, ok := os.LookupEnv(k); ok {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err == nil {
			return b
		}
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(k); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil {
			return d
		}
	}
	return def
}

// mustPool parses a proxy pool and panics on an invalid entry. Load() cannot
// return a partial config safely, so an invalid pool is surfaced as an error
// from Validate instead; this keeps the zero-value path simple.
func mustPool(s string) []string {
	pool, err := ProxyPool(s)
	if err != nil {
		// Recorded in invalidPool; Validate reports it.
		invalidPool = err
		return nil
	}
	return pool
}

// invalidPool holds the first proxy-pool parse error seen by Load.
var invalidPool error
