package cdp

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNoTarget indicates the browser exposed no usable page target.
var ErrNoTarget = errors.New("cdp: no page target available")

// Target is one entry from Target.getTargets.
type Target struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Attached bool   `json:"attached"`
}

// Targets returns the browser's current targets. Call on the root conn.
func (c *Conn) Targets(ctx context.Context) ([]Target, error) {
	var res struct {
		TargetInfos []Target `json:"targetInfos"`
	}
	if err := c.Call(ctx, "Target.getTargets", nil, &res); err != nil {
		return nil, err
	}
	return res.TargetInfos, nil
}

// attach attaches to targetID and returns a Page on a flattened session.
func (c *Conn) attach(ctx context.Context, targetID, tag string) (*Page, error) {
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.Call(ctx, "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	}, &att); err != nil {
		return nil, fmt.Errorf("attach to target %s: %w", targetID, err)
	}
	if att.SessionID == "" {
		return nil, fmt.Errorf("attach to target %s: empty session id", targetID)
	}
	sess := c.Session(att.SessionID)
	p := &Page{conn: sess, Tag: tag}
	if err := sess.Call(ctx, "Runtime.enable", nil, nil); err != nil {
		return nil, fmt.Errorf("runtime.enable on %s: %w", tag, err)
	}
	_ = sess.Call(ctx, "Page.enable", nil, nil)
	return p, nil
}

// AttachToPage binds to the best existing page target: an http(s) page first,
// then any page, then a new tab.
func AttachToPage(ctx context.Context, root *Conn, tag string) (*Page, error) {
	targets, err := root.Targets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}

	var httpPage, anyPage *Target
	for i := range targets {
		t := &targets[i]
		if t.Type != "page" {
			continue
		}
		if strings.HasPrefix(t.URL, "http") && httpPage == nil {
			httpPage = t
		}
		if anyPage == nil {
			anyPage = t
		}
	}
	switch {
	case httpPage != nil:
		if p, err := root.attach(ctx, httpPage.TargetID, tag); err == nil {
			return p, nil
		}
		// Fall through to a fresh tab if attaching raced with a close.
		if anyPage != nil && anyPage != httpPage {
			if p, err := root.attach(ctx, anyPage.TargetID, tag); err == nil {
				return p, nil
			}
		}
	case anyPage != nil:
		if p, err := root.attach(ctx, anyPage.TargetID, tag); err == nil {
			return p, nil
		}
	}
	return NewPageTarget(ctx, root, tag)
}

// NewPageTarget creates a fresh about:blank tab and attaches to it.
func NewPageTarget(ctx context.Context, root *Conn, tag string) (*Page, error) {
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := root.Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		return nil, fmt.Errorf("create target: %w", err)
	}
	if created.TargetID == "" {
		return nil, ErrNoTarget
	}
	return root.attach(ctx, created.TargetID, tag)
}
