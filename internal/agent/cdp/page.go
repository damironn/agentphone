package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Page wraps a Conn with page-level helpers.
type Page struct {
	conn *Conn
	// Tag is a human label for logs (e.g. the account email).
	Tag string
}

// Conn exposes the underlying connection.
func (p *Page) Conn() *Conn { return p.conn }

// Close detaches the page session and closes the shared socket.
func (p *Page) Close() error { return p.conn.Close() }

// Detach drops only this page session.
func (p *Page) Detach(ctx context.Context) error { return p.conn.Detach(ctx) }

type evaluateResult struct {
	Result struct {
		Type                string          `json:"type"`
		Subtype             string          `json:"subtype"`
		Description         string          `json:"description"`
		Value               json.RawMessage `json:"value"`
		UnserializableValue string          `json:"unserializableValue"`
	} `json:"result"`
	ExceptionDetails *struct {
		Text      string `json:"text"`
		Exception struct {
			Description string `json:"description"`
		} `json:"exception"`
	} `json:"exceptionDetails"`
}

// Call is a passthrough to the connection.
func (p *Page) Call(ctx context.Context, method string, params any, out any) error {
	return p.conn.Call(ctx, method, params, out)
}

// Eval runs a JavaScript expression and decodes its JSON value into out.
//
// The expression is wrapped in an async IIFE, so "await" is available. A page
// exception is returned as an error carrying the JS stack.
func (p *Page) Eval(ctx context.Context, expr string, out any) error {
	wrapped := "(async () => { " + expr + " })()"
	params := map[string]any{
		"expression":                  wrapped,
		"awaitPromise":                true,
		"returnByValue":               true,
		"userGesture":                 true,
		"timeout":                     int64(30000),
		"allowUnsafeEvalBlockedByCSP": true,
	}
	var res evaluateResult
	if err := p.conn.Call(ctx, "Runtime.evaluate", params, &res); err != nil {
		return fmt.Errorf("eval: %w", err)
	}
	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Exception.Description
		if msg == "" {
			msg = res.ExceptionDetails.Text
		}
		return fmt.Errorf("js exception: %s", msg)
	}
	if out == nil {
		return nil
	}
	if len(res.Result.Value) == 0 {
		if res.Result.UnserializableValue != "" {
			return json.Unmarshal([]byte(res.Result.UnserializableValue), out)
		}
		return fmt.Errorf("eval: empty result (type=%s subtype=%s)", res.Result.Type, res.Result.Subtype)
	}
	return json.Unmarshal(res.Result.Value, out)
}

// EvalString runs JS and returns a string value.
func (p *Page) EvalString(ctx context.Context, expr string) (string, error) {
	var s string
	err := p.Eval(ctx, expr, &s)
	return s, err
}

// EvalBool runs JS and returns a bool value.
func (p *Page) EvalBool(ctx context.Context, expr string) (bool, error) {
	var b bool
	err := p.Eval(ctx, expr, &b)
	return b, err
}

// Navigate loads a URL and waits for the load event.
func (p *Page) Navigate(ctx context.Context, url string) error {
	body := map[string]any{"url": url}
	var res struct {
		FrameID   string `json:"frameId"`
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := p.conn.Call(ctx, "Page.navigate", body, &res); err != nil {
		// A navigation race surfaces as "Cannot navigate" on some targets;
		// retry once after a short settle.
		time.Sleep(300 * time.Millisecond)
		res = struct {
			FrameID   string `json:"frameId"`
			LoaderID  string `json:"loaderId"`
			ErrorText string `json:"errorText"`
		}{}
		if err2 := p.conn.Call(ctx, "Page.navigate", body, &res); err2 != nil {
			return err2
		}
	}
	if res.ErrorText != "" {
		return fmt.Errorf("navigate %s: %s", url, res.ErrorText)
	}
	return nil
}

// WaitDocumentReady polls document.readyState until complete.
func (p *Page) WaitDocumentReady(ctx context.Context) error {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			var state string
			if err := p.Eval(ctx, "return document.readyState", &state); err != nil {
				continue // context may be swapping mid-navigation
			}
			if state == "complete" {
				return nil
			}
		}
	}
}

// WaitURL waits until the current location href contains substr.
func (p *Page) WaitURL(ctx context.Context, substr string) (string, error) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var last string
	for {
		select {
		case <-ctx.Done():
			return last, fmt.Errorf("wait url %q: %w (last=%s)", substr, ctx.Err(), last)
		case <-tick.C:
			href, err := p.EvalString(ctx, "return location.href")
			if err != nil {
				continue
			}
			last = href
			if contains(href, substr) {
				return href, nil
			}
		}
	}
}

// WaitFor polls a boolean JS predicate until true or the context expires.
func (p *Page) WaitFor(ctx context.Context, label, predicate string) error {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait %s: %w", label, ctx.Err())
		case <-tick.C:
			ok, err := p.EvalBool(ctx, "return !!( "+predicate+" )")
			if err != nil {
				continue
			}
			if ok {
				return nil
			}
		}
	}
}

// Sleep pauses until d elapses or ctx is cancelled.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// IsClosed reports whether the connection has been torn down.
func (p *Page) IsClosed() bool { return p.conn.IsClosed() }

func contains(h, sub string) bool { return strings.Contains(h, sub) }

// CurrentURL returns the current location.
func (p *Page) CurrentURL(ctx context.Context) (string, error) {
	return p.EvalString(ctx, "return location.href")
}

// Title returns document.title.
func (p *Page) Title(ctx context.Context) (string, error) {
	return p.EvalString(ctx, "return document.title")
}

// PhoneNumber extracts the first pinned phone number in the DOM (E.164-ish).
func (p *Page) PhoneNumber(ctx context.Context) (string, error) {
	return p.EvalString(ctx, `
		const norm = s => (s||'').replace(/[^\d+]/g,'');
		const hits=[...document.querySelectorAll('span, div, strong')]
			.map(e=>(e.innerText||'').trim())
			.filter(t=>/^\+1\s?\d{3}[\s.-]?\d{3}[\s.-]?\d{4}$/.test(t));
		return hits.length ? norm(hits[0]) : '';`)
}
