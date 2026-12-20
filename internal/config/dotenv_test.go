package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadDotEnv covers the bug that made a documented setup fail: the README
// said `cp .env.example .env`, but nothing read the file.
func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := `# comment
BROWSER_USE_API_KEY=bu_test_123
export AP_WORKERS=3
QUOTED="has spaces"
EMPTY=
AP_ALREADY=from-file
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	// A real environment value must win over the file.
	t.Setenv("AP_ALREADY", "from-env")
	t.Setenv("BROWSER_USE_API_KEY", "")

	if err := LoadDotEnv(path); err != nil {
		t.Fatalf("LoadDotEnv: %v", err)
	}
	cases := map[string]string{
		"BROWSER_USE_API_KEY": "bu_test_123",
		"AP_WORKERS":          "3",
		"QUOTED":              "has spaces",
		"EMPTY":               "",
		"AP_ALREADY":          "from-env", // parent wins
	}
	for k, want := range cases {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestLoadDotEnvMissingIsFine(t *testing.T) {
	if err := LoadDotEnv(filepath.Join(t.TempDir(), "nope", ".env")); err != nil {
		t.Errorf("missing .env must not error, got %v", err)
	}
}

// TestLoadReadsDotEnv proves config.Load() actually picks the file up.
func TestLoadReadsDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("BROWSER_USE_API_KEY=bu_from_dotenv\nAP_WORKERS=4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AP_ENV_FILE", path)
	t.Setenv("BROWSER_USE_API_KEY", "")
	t.Setenv("AP_WORKERS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.BrowserUse.APIKey != "bu_from_dotenv" {
		t.Errorf("api key = %q, want value from .env", cfg.BrowserUse.APIKey)
	}
	if cfg.Runner.Workers != 4 {
		t.Errorf("workers = %d, want 4 from .env", cfg.Runner.Workers)
	}
}
