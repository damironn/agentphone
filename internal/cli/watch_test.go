package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/damironn/agentphone/internal/platform/agentphone"
)

// pollServer serves /v1/numbers and a message list that grows over time, so the
// watcher's de-duplication can be observed.
func pollServer(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	current := &[]map[string]any{}
	var mu = make(chan struct{}, 1)
	mu <- struct{}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-mu
		defer func() { mu <- struct{}{} }()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/numbers" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "num_1", "phoneNumber": "+14155550199", "status": "active", "type": "sms"},
			}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": *current, "hasMore": false})
	}))
	return srv, current
}

func push(c *[]map[string]any, mu *chan struct{}, m map[string]any) {
	<-*mu
	*c = append([]map[string]any{m}, *c...) // newest first, like the API
	*mu <- struct{}{}
}

// TestWatchEmitsEachMessageOnce is the core promise of polling: a message that
// keeps appearing in the list must be printed exactly once.
func TestWatchEmitsEachMessageOnce(t *testing.T) {
	srv, current := pollServer(t)
	defer srv.Close()
	mu := make(chan struct{}, 1)
	mu <- struct{}{}

	c := agentphone.New("k", srv.URL)

	// Capture stdout.
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		time.Sleep(300 * time.Millisecond)
		push(current, &mu, map[string]any{"id": "m1", "body": "CODE 111", "direction": "inbound", "channel": "sms", "fromNumber": "+15550001"})
		time.Sleep(400 * time.Millisecond)
		// Same message still present plus a newer one.
		push(current, &mu, map[string]any{"id": "m2", "body": "CODE 222", "direction": "inbound", "channel": "sms", "fromNumber": "+15550002"})
	}()

	code := watchMessages(ctx, c, "num_1", time.Second, 20, false, false)
	w.Close()
	os.Stdout = old
	out := <-done

	if code != 0 {
		t.Errorf("watch exit = %d, want 0", code)
	}
	if n := strings.Count(out, "CODE 111"); n != 1 {
		t.Errorf("CODE 111 printed %d times, want exactly 1", n)
	}
	if n := strings.Count(out, "CODE 222"); n != 1 {
		t.Errorf("CODE 222 printed %d times, want exactly 1", n)
	}
}

// TestWatchFollowShowsHistory covers --follow printing what already exists.
func TestWatchFollowShowsHistory(t *testing.T) {
	srv, current := pollServer(t)
	defer srv.Close()
	mu := make(chan struct{}, 1)
	mu <- struct{}{}
	push(current, &mu, map[string]any{"id": "old1", "body": "OLD CODE", "direction": "inbound", "channel": "sms"})

	c := agentphone.New("k", srv.URL)

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	watchMessages(ctx, c, "num_1", time.Second, 20, true, false)

	w.Close()
	os.Stdout = old
	out := <-done
	if !strings.Contains(out, "OLD CODE") {
		t.Errorf("--follow should print existing messages, got:\n%s", out)
	}
}

// TestWatchRejectsTinyInterval keeps a misconfiguration from hammering the API.
func TestWatchRejectsTinyInterval(t *testing.T) {
	srv, _ := pollServer(t)
	defer srv.Close()
	c := agentphone.New("k", srv.URL)
	if code := watchMessages(context.Background(), c, "num_1", 10*time.Millisecond, 20, false, false); code != 2 {
		t.Errorf("exit = %d, want 2 for a sub-second interval", code)
	}
}
