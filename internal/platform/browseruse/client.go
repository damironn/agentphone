// Package browseruse is a thin, typed client for the Browser Use Public API v4.
//
// Only the browser-session surface is implemented: create, get, patch (stop),
// and list. The browser exposes a CDP URL that internal/agent/cdp drives.
package browseruse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultBaseURL is the v4 API root.
const DefaultBaseURL = "https://api.browser-use.com/api/v4"

// APIKeyHeader is the auth header name required by v4.
const APIKeyHeader = "X-Browser-Use-API-Key"

// Client talks to the Browser Use v4 API.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// Option customizes a Client.
type Option func(*Client)

// WithBaseURL overrides the API root (tests, staging).
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = strings.TrimRight(u, "/") } }

// WithHTTPClient injects an http.Client (timeouts, transport).
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

// New builds a client. An empty apiKey is allowed here so that the client can
// be constructed before key validation, but every call will then fail with 401.
func New(apiKey string, opts ...Option) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 60 * time.Second},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// CreateBrowserRequest is the body of POST /browsers.
type CreateBrowserRequest struct {
	ProfileID           string            `json:"profileId,omitempty"`
	NetworkPolicyID     string            `json:"networkPolicyId,omitempty"`
	ProxyCountryCode    *string           `json:"proxyCountryCode,omitempty"`
	Metadata            map[string]string `json:"metadata,omitempty"`
	Timeout             int               `json:"timeout,omitempty"`
	BrowserScreenWidth  int               `json:"browserScreenWidth,omitempty"`
	BrowserScreenHeight int               `json:"browserScreenHeight,omitempty"`
	AllowResizing       bool              `json:"allowResizing,omitempty"`
	PDFRendererEnabled  *bool             `json:"pdfRendererEnabled,omitempty"`
	SolveCaptchas       *bool             `json:"solveCaptchas,omitempty"`
	EnableRecording     bool              `json:"enableRecording,omitempty"`
}

// BrowserSession mirrors the v4 browser view. Cost fields are decimal strings
// in the API, so they stay strings here.
type BrowserSession struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"`
	LiveURL       *string           `json:"liveUrl"`
	CDPURL        *string           `json:"cdpUrl"`
	TimeoutAt     time.Time         `json:"timeoutAt"`
	StartedAt     time.Time         `json:"startedAt"`
	FinishedAt    *time.Time        `json:"finishedAt"`
	ProxyUsedMB   string            `json:"proxyUsedMb"`
	BrowserCost   string            `json:"browserCost"`
	ProxyCost     string            `json:"proxyCost"`
	SolveCaptchas bool              `json:"solveCaptchas"`
	Metadata      map[string]string `json:"metadata"`
}

// Error is a non-2xx API response.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string {
	return fmt.Sprintf("browser-use api: status %d: %s", e.Status, truncate(e.Body, 400))
}

// IsNotFound reports a 404 from the API.
func IsNotFound(err error) bool {
	var ae *Error
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// Create provisions a browser session.
func (c *Client) Create(ctx context.Context, req CreateBrowserRequest, idempotencyKey string) (*BrowserSession, error) {
	var out BrowserSession
	hdr := map[string]string{}
	if idempotencyKey != "" {
		hdr["Idempotency-Key"] = idempotencyKey
	}
	if err := c.do(ctx, http.MethodPost, "/browsers", req, &out, hdr); err != nil {
		return nil, err
	}
	return &out, nil
}

// Get fetches one browser session.
func (c *Client) Get(ctx context.Context, id string) (*BrowserSession, error) {
	var out BrowserSession
	if err := c.do(ctx, http.MethodGet, "/browsers/"+id, nil, &out, nil); err != nil {
		return nil, err
	}
	return &out, nil
}

// Patch applies an update to a session. The v4 contract takes an action
// envelope, e.g. {"action":"stop"}.
func (c *Client) Patch(ctx context.Context, id string, body UpdateBrowserSessionRequest) (*BrowserSession, error) {
	var out BrowserSession
	if err := c.do(ctx, http.MethodPatch, "/browsers/"+id, body, &out, nil); err != nil {
		return nil, err
	}
	return &out, nil
}

// Stop ends the session and refunds unused time. Stopping an already-stopped or
// vanished session is treated as success.
func (c *Client) Stop(ctx context.Context, id string) error {
	_, err := c.Patch(ctx, id, UpdateBrowserSessionRequest{Action: ActionStop})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// UpdateBrowserSessionRequest is the body of PATCH /browsers/{id}.
type UpdateBrowserSessionRequest struct {
	Action string `json:"action"`
}

// ActionStop is the only action v4 exposes.
const ActionStop = "stop"

func (c *Client) do(ctx context.Context, method, path string, body any, out any, hdr map[string]string) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set(APIKeyHeader, c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &Error{Status: resp.StatusCode, Body: string(raw)}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
