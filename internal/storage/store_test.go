package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppendAndLoad(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	recs := []Record{
		{Email: "a@x.com", AccountKey: "a-x-com", OK: true, Step: "done", At: time.Now().UTC()},
		{Email: "b@x.com", AccountKey: "b-x-com", OK: false, Step: "google_password", Error: "bad creds", At: time.Now().UTC()},
	}
	for _, r := range recs {
		if err := s.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d records, want 2", len(got))
	}
	if got[1].Step != "google_password" || got[1].Error != "bad creds" {
		t.Errorf("record roundtrip lost data: %+v", got[1])
	}

	done := DoneKeys(got)
	if !done["a-x-com"] || done["b-x-com"] {
		t.Errorf("DoneKeys must only include successes: %v", done)
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	recs, err := Load(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("missing file must not error: %v", err)
	}
	if len(recs) != 0 {
		t.Errorf("expected no records, got %d", len(recs))
	}
}

func TestLoadToleratesTruncatedLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "results.jsonl")
	content := `{"email":"a@x.com","accountKey":"a","ok":true,"step":"done","at":"2026-01-01T00:00:00Z"}
{"email":"b@x.com","accountK`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, err := Load(dir)
	if err != nil {
		t.Fatalf("truncated tail must not fail the load: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("want 1 good record, got %d", len(recs))
	}
}

// TestMaskKeyNeverExposesFullKey ensures the ledger mask is not reversible.
func TestMaskKeyNeverExposesFullKey(t *testing.T) {
	key := "test-key-abcdefghijklmnopqrstuvwxyz0123456789"
	masked := MaskKey(key)
	if masked == key {
		t.Fatal("mask returned the whole key")
	}
	if strings.Contains(masked, key[12:28]) {
		t.Errorf("mask leaks a long interior run: %q", masked)
	}
	if !strings.HasPrefix(masked, key[:10]) {
		t.Errorf("mask should keep a recognizable prefix: %q", masked)
	}
	// Short values are fully hidden.
	if got := MaskKey("short"); got != "***" {
		t.Errorf("short key should be fully masked, got %q", got)
	}
}

// TestSecretsFileIsPrivate checks the 0600 file / 0700 dir contract.
func TestSecretsFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append(Secret{
		Email:  "a@x.com",
		APIKey: "test-key-0123456789abcdef0123456789abcdef",
		At:     time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("secrets file mode = %o, want 600", perm)
	}
	di, err := os.Stat(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if perm := di.Mode().Perm(); perm != 0o700 {
		t.Errorf("secrets dir mode = %o, want 700", perm)
	}

	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "test-key-0123456789abcdef0123456789abcdef") {
		t.Error("secret was not persisted")
	}
}

// TestLedgerDoesNotContainSecret proves the ordinary results file stays clean.
func TestLedgerDoesNotContainSecret(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := "test-key-SECRETSECRETSECRETSECRETSECRET"
	if err := store.Append(Record{
		Email: "a@x.com", AccountKey: "a", OK: true, Step: "done",
		APIKeyPreview: MaskKey(key), At: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()

	raw, err := os.ReadFile(filepath.Join(dir, "results.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRETSECRET") {
		t.Fatal("full API key leaked into results.jsonl")
	}
}
