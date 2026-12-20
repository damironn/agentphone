package agentphone

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeNumber(t *testing.T) {
	// Dummy 555 numbers: real account numbers must never live in the repo.
	cases := []struct{ in, want string }{
		{in: "+14155550199", want: "+14155550199"},
		{in: "4155550199", want: "+14155550199"},
		{in: "14155550199", want: "+14155550199"},
		{in: "+1 (415) 555-0199", want: "+14155550199"},
		{in: "+14155550199+14155550199", want: "+14155550199"}, // doubled by the UI
		{in: "1415555019914155550199", want: "+14155550199"},
		{in: "  +1 415 555 0199  ", want: "+14155550199"},
	}
	for _, c := range cases {
		if got := NormalizeNumber(c.in); got != c.want {
			t.Errorf("NormalizeNumber(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := NormalizeNumber("abc"); got != "" {
		t.Errorf("garbage should normalize to empty, got %q", got)
	}
}

func TestResolveNumberAndMessages(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/numbers":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []Number{
				{ID: "num_1", PhoneNumber: "+14155550199", Status: "active", Type: "sms", AgentID: "agt_1"},
				{ID: "num_2", PhoneNumber: "+14155550188", Status: "active", Type: "sms", AgentID: "agt_2"},
			}})
		case "/v1/numbers/num_2/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []Message{
				{ID: "m1", Body: "Your code is 123456", FromNumber: "+15550001111", Direction: "inbound", Channel: "sms"},
			}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := New("sk_test", srv.URL)
	ctx := context.Background()

	// Typed the way a user would, not as the API stores it.
	n, err := c.ResolveNumber(ctx, "(415) 555-0188")
	if err != nil {
		t.Fatalf("ResolveNumber: %v", err)
	}
	if n.ID != "num_2" || n.AgentID != "agt_2" {
		t.Errorf("resolved wrong number: %+v", n)
	}
	if gotAuth != "Bearer sk_test" {
		t.Errorf("auth header = %q", gotAuth)
	}

	msgs, err := c.Messages(ctx, n.ID, 5)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Body != "Your code is 123456" {
		t.Errorf("unexpected messages: %+v", msgs)
	}
	if gotPath != "/v1/numbers/num_2/messages" {
		t.Errorf("path = %q", gotPath)
	}
}

func TestResolveNumberUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []Number{
			{ID: "num_1", PhoneNumber: "+14155550199"},
		}})
	}))
	defer srv.Close()

	c := New("k", srv.URL)
	_, err := c.ResolveNumber(context.Background(), "+19999999999")
	if err == nil {
		t.Fatal("expected error for unknown number")
	}
	if !contains(err.Error(), "+14155550199") {
		t.Errorf("error should list known numbers: %v", err)
	}
}

func TestMessagesUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"detail":"Not authenticated"}`))
	}))
	defer srv.Close()

	c := New("bad", srv.URL)
	_, err := c.Messages(context.Background(), "num_1", 5)
	if err == nil {
		t.Fatal("expected error")
	}
	if StatusOf(err) != 401 {
		t.Errorf("StatusOf = %d, want 401", StatusOf(err))
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}
