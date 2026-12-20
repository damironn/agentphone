// Package agentphone is a minimal client for the AgentPhone SMS API.
//
// It only implements what the runner needs after signup: resolve a number's
// id/agentId from its phone number, and read inbound messages. Auth is the
// per-account API key created by the flow, so no session cookies are involved.
package agentphone

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the API root used by the dashboard bundle.
const DefaultBaseURL = "https://api.agentphone.ai"

// Client calls the AgentPhone API with one account's API key.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New builds a client. An empty baseURL falls back to DefaultBaseURL.
func New(apiKey, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Number is one number owned by the account.
type Number struct {
	ID          string `json:"id"`
	PhoneNumber string `json:"phoneNumber"`
	Country     string `json:"country"`
	Status      string `json:"status"`
	Type        string `json:"type"`
	AgentID     string `json:"agentId"`
}

// Error is a non-2xx API response.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string {
	b := e.Body
	if len(b) > 300 {
		b = b[:300] + "…"
	}
	return fmt.Sprintf("agentphone api: status %d: %s", e.Status, b)
}

// StatusOf returns the HTTP status carried by err, or 0.
func StatusOf(err error) int {
	if ae, ok := err.(*Error); ok {
		return ae.Status
	}
	return 0
}

// Numbers lists the account's numbers.
func (c *Client) Numbers(ctx context.Context) ([]Number, error) {
	var out struct {
		Data []Number `json:"data"`
	}
	if err := c.get(ctx, "/v1/numbers", nil, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// ResolveNumber finds the number record whose phoneNumber matches, accepting
// either E.164 (+14155550199) or the messy duplications a page can produce
// (e.g. "+14155550199+14155550199").
func (c *Client) ResolveNumber(ctx context.Context, phone string) (*Number, error) {
	want := NormalizeNumber(phone)
	if len(want) < 8 {
		return nil, fmt.Errorf("agentphone: %q is not a usable phone number", phone)
	}
	nums, err := c.Numbers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range nums {
		if NormalizeNumber(nums[i].PhoneNumber) == want {
			return &nums[i], nil
		}
	}
	var seen []string
	for _, n := range nums {
		seen = append(seen, n.PhoneNumber)
	}
	if len(seen) == 0 {
		return nil, fmt.Errorf("agentphone: account has no numbers")
	}
	return nil, fmt.Errorf("agentphone: %s not found among account numbers (%s)", want, strings.Join(seen, ", "))
}

// Message is one inbound or outbound message.
type Message struct {
	ID         string `json:"id"`
	Body       string `json:"body"`
	FromNumber string `json:"fromNumber"`
	ToNumber   string `json:"toNumber"`
	Direction  string `json:"direction"`
	Channel    string `json:"channel"`
	Status     string `json:"status"`
	ReceivedAt string `json:"receivedAt"`
}

// Messages reads messages for a number id, newest first.
func (c *Client) Messages(ctx context.Context, numberID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 20
	}
	q := url.Values{}
	q.Set("limit", fmt.Sprint(limit))
	var out struct {
		Data []Message `json:"data"`
	}
	if err := c.get(ctx, "/v1/numbers/"+url.PathEscape(numberID)+"/messages", q, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := c.baseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &Error{Status: resp.StatusCode, Body: string(raw)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// NormalizeNumber strips everything but digits and a leading '+', then keeps at
// most one country code, so page artefacts cannot break a lookup.
func NormalizeNumber(s string) string {
	s = strings.TrimSpace(s)
	digits := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits = append(digits, s[i])
		}
	}
	d := string(digits)
	if d == "" {
		return ""
	}
	// Collapse a doubled number from the UI (E.164 repeated).
	if len(d)%2 == 0 {
		half := d[:len(d)/2]
		if half == d[len(d)/2:] && len(half) >= 8 {
			d = half
		}
	}
	// Drop a leading country code 1 for 11-digit US numbers.
	if len(d) == 11 && d[0] == '1' {
		d = d[1:]
	}
	return "+1" + d
}
