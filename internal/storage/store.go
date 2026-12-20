// Package storage persists run results as newline-delimited JSON so a run can
// be inspected, resumed, and diffed without a database.
package storage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Record is one account's outcome, appended to results.jsonl.
type Record struct {
	Email       string `json:"email"`
	AccountKey  string `json:"accountKey"`
	OK          bool   `json:"ok"`
	Step        string `json:"step"`
	Error       string `json:"error,omitempty"`
	PhoneNumber string `json:"phoneNumber,omitempty"`
	// NumberID and AgentID are the API identifiers, so a run's number can be
	// addressed later without searching for it.
	NumberID string `json:"numberId,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	// APIKeyPreview is a masked fragment for identification only. The full key
	// is written to a separate 0600 file (see Secrets) because it cannot be
	// viewed again after creation.
	APIKeyPreview string    `json:"apiKeyPreview,omitempty"`
	APIKeyFile    string    `json:"apiKeyFile,omitempty"`
	SessionID     string    `json:"sessionId,omitempty"`
	LiveURL       string    `json:"liveUrl,omitempty"`
	RecordingURL  string    `json:"recordingUrl,omitempty"`
	Country       string    `json:"country,omitempty"`
	ProxyCountry  string    `json:"proxyCountry,omitempty"`
	Attempt       int       `json:"attempt"`
	DurationMS    int64     `json:"durationMs"`
	At            time.Time `json:"at"`
}

// Store appends records to a JSONL file. It is safe for concurrent use.
type Store struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

// Open creates the output directory and opens results.jsonl for appending.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create out dir: %w", err)
	}
	path := filepath.Join(dir, "results.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open results: %w", err)
	}
	return &Store{f: f, path: path}, nil
}

// Path returns the results file path.
func (s *Store) Path() string { return s.path }

// Append writes one record and flushes it.
func (s *Store) Append(r Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.f.Write(append(b, '\n')); err != nil {
		return err
	}
	return s.f.Sync()
}

// Close closes the file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Close()
}

// Load returns every record already written (for resume decisions).
func Load(dir string) ([]Record, error) {
	path := filepath.Join(dir, "results.jsonl")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err != nil {
			continue // tolerate partial trailing writes
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// DoneKeys reports which account keys already succeeded.
func DoneKeys(records []Record) map[string]bool {
	out := make(map[string]bool, len(records))
	for _, r := range records {
		if r.OK {
			out[r.AccountKey] = true
		}
	}
	return out
}

// Secret is one credential captured during a run.
type Secret struct {
	Email  string    `json:"email"`
	APIKey string    `json:"apiKey"`
	At     time.Time `json:"at"`
}

// Secrets writes API keys to dir/secrets.jsonl with 0600 permissions and a 0700
// directory. The key is shown only once by the provider, so it must be stored,
// but it must not sit in the same world-readable ledger as run outcomes.
type Secrets struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

// OpenSecrets creates the secrets file, tightening permissions on both the
// file and any existing directory mode that is too permissive.
func OpenSecrets(dir string) (*Secrets, error) {
	secretDir := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		return nil, fmt.Errorf("create secrets dir: %w", err)
	}
	// MkdirAll respects an existing mode; enforce it explicitly.
	if err := os.Chmod(secretDir, 0o700); err != nil {
		return nil, fmt.Errorf("chmod secrets dir: %w", err)
	}
	path := filepath.Join(secretDir, "api-keys.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open secrets file: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, fmt.Errorf("chmod secrets file: %w", err)
	}
	return &Secrets{f: f, path: path}, nil
}

// Path returns the secrets file path.
func (s *Secrets) Path() string { return s.path }

// Append writes one secret and flushes it.
func (s *Secrets) Append(sec Secret) error {
	b, err := json.Marshal(sec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.f.Write(append(b, '\n')); err != nil {
		return err
	}
	return s.f.Sync()
}

// Close closes the file.
func (s *Secrets) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Close()
}

// MaskKey renders a key as a recognizable but unusable fragment.
func MaskKey(k string) string {
	if len(k) <= 14 {
		return "***"
	}
	return k[:10] + "…" + k[len(k)-4:]
}

// LoadSecrets reads the API keys file into email → key.
//
// A missing file is not an error: a workspace that never created a key simply
// has nothing to offer.
func LoadSecrets(dir string) (map[string]string, error) {
	path := filepath.Join(dir, "secrets", "api-keys.jsonl")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make(map[string]string)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var s Secret
		if err := json.Unmarshal(line, &s); err != nil {
			continue
		}
		if s.Email != "" && s.APIKey != "" {
			out[s.Email] = s.APIKey
		}
	}
	return out, sc.Err()
}
