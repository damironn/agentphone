package config

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAccounts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "accounts.txt")
	content := `# comment line

user1@example.com|pass one
user2@example.com|p@ss|with|pipes
	user3@example.com	tabbedpass
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	accs, err := LoadAccounts(path)
	if err != nil {
		t.Fatalf("LoadAccounts: %v", err)
	}
	if len(accs) != 3 {
		t.Fatalf("got %d accounts, want 3", len(accs))
	}
	if accs[0].Email != "user1@example.com" || accs[0].Password != "pass one" {
		t.Errorf("first account wrong: %+v", accs[0])
	}
	// SplitN keeps pipes inside the password.
	if accs[1].Password != "p@ss|with|pipes" {
		t.Errorf("pipe password mangled: %q", accs[1].Password)
	}
	if accs[2].Password != "tabbedpass" {
		t.Errorf("tab separator not handled: %q", accs[2].Password)
	}
}

func TestLoadAccountsRejectsMalformed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.txt")
	_ = os.WriteFile(path, []byte("nopassword\n"), 0o600)
	if _, err := LoadAccounts(path); err == nil {
		t.Fatal("expected error for missing password")
	}
}

func TestLoadAccountsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.txt")
	_ = os.WriteFile(path, []byte("# only comments\n"), 0o600)
	if _, err := LoadAccounts(path); err == nil {
		t.Fatal("expected error for empty file")
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"User.Name+tag@Example.COM": "user-name-tag-example-com",
		"a@b.co":                    "a-b-co",
		"---":                       "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRandomAnswersAvoidsOther(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	for i := 0; i < 200; i++ {
		a := RandomAnswers(r)
		if a.UseCase.Value == "other" || a.ReferralSource.Value == "other" ||
			a.PriorityFeature.Value == "other" || a.IntegrationMethod.Value == "other" {
			t.Fatalf("random answer picked 'other': %+v", a)
		}
		p := a.Payload()
		if len(p) != 4 {
			t.Fatalf("payload must carry all four keys, got %v", p)
		}
		for _, k := range []string{"useCase", "integrationMethod", "priorityFeature", "referralSource"} {
			if p[k] == "" {
				t.Fatalf("payload missing %s", k)
			}
		}
	}
}

func TestRandomAnswersLabelsMatchOptions(t *testing.T) {
	// The driver selects by visible label, so every option must have one.
	r := rand.New(rand.NewSource(7))
	a := RandomAnswers(r)
	if a.UseCase.Label == "" || a.IntegrationMethod.Label == "" ||
		a.PriorityFeature.Label == "" || a.ReferralSource.Label == "" {
		t.Fatalf("option is missing a label: %+v", a)
	}
}

func TestValidate(t *testing.T) {
	base := &Config{
		BrowserUse: BrowserUse{APIKey: "k", TimeoutMin: 60},
		Flow:       Flow{Country: "US"},
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	noKey := *base
	noKey.BrowserUse.APIKey = ""
	if err := noKey.Validate(); err == nil {
		t.Error("empty api key must fail validation")
	}

	badCountry := *base
	badCountry.Flow.Country = "ID"
	if err := badCountry.Validate(); err == nil {
		t.Error("unsupported country must fail validation")
	}

	tooLong := *base
	tooLong.BrowserUse.TimeoutMin = 300
	if err := tooLong.Validate(); err == nil {
		t.Error("timeout above 240 must fail validation")
	}
}
