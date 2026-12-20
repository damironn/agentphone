package browseruse

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateSendsAuthAndBody(t *testing.T) {
	var gotKey, gotPath, gotIdem string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get(APIKeyHeader)
		gotIdem = r.Header.Get("Idempotency-Key")
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"sess-1","status":"active","timeoutAt":"2026-01-01T00:00:00Z","startedAt":"2026-01-01T00:00:00Z","cdpUrl":"https://h/cdp","liveUrl":"https://h/live","proxyUsedMb":"0","browserCost":"0","proxyCost":"0","solveCaptchas":true,"metadata":{"project":"agentphone"}}`))
	}))
	defer srv.Close()

	c := New("test-key", WithBaseURL(srv.URL))
	yes := true
	sess, err := c.Create(context.Background(), CreateBrowserRequest{
		Timeout:       30,
		SolveCaptchas: &yes,
		Metadata:      map[string]string{"project": "agentphone"},
	}, "idem-1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if gotKey != "test-key" {
		t.Errorf("api key header = %q", gotKey)
	}
	if gotIdem != "idem-1" {
		t.Errorf("idempotency header = %q", gotIdem)
	}
	if gotPath != "/browsers" {
		t.Errorf("path = %q", gotPath)
	}
	if gotBody["timeout"] != float64(30) {
		t.Errorf("timeout not sent: %v", gotBody["timeout"])
	}
	if sess.ID != "sess-1" || sess.Status != "active" {
		t.Errorf("unexpected session: %+v", sess)
	}
	if sess.CDPURL == nil || *sess.CDPURL != "https://h/cdp" {
		t.Errorf("cdpUrl not decoded: %+v", sess.CDPURL)
	}
}

func TestStopUsesActionEnvelope(t *testing.T) {
	var method, path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte(`{"id":"x","status":"stopped","timeoutAt":"2026-01-01T00:00:00Z","startedAt":"2026-01-01T00:00:00Z"}`))
	}))
	defer srv.Close()

	c := New("k", WithBaseURL(srv.URL))
	if err := c.Stop(context.Background(), "abc"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if method != http.MethodPatch || path != "/browsers/abc" {
		t.Errorf("got %s %s", method, path)
	}
	if body["action"] != "stop" {
		t.Errorf("expected {\"action\":\"stop\"}, got %v", body)
	}
}

func TestStopSwallowsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"detail":"Session not found"}`))
	}))
	defer srv.Close()

	c := New("k", WithBaseURL(srv.URL))
	if err := c.Stop(context.Background(), "gone"); err != nil {
		t.Fatalf("404 on stop must be treated as success, got %v", err)
	}
}

func TestErrorSurfacesStatusAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(402)
		_, _ = w.Write([]byte(`{"detail":"Insufficient credits"}`))
	}))
	defer srv.Close()

	c := New("k", WithBaseURL(srv.URL))
	_, err := c.Create(context.Background(), CreateBrowserRequest{}, "")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "402") || !strings.Contains(err.Error(), "Insufficient") {
		t.Errorf("error lost detail: %v", err)
	}
}
