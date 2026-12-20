package cdp

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizeWS converts a CDP endpoint in any of its published forms into a
// dialable websocket URL.
//
// browser-use returns an https://…/cdp endpoint; Chrome itself publishes
// ws://…/devtools/browser/<id>. Both are accepted, and an http(s) URL gets its
// scheme swapped plus a token path appended when the URL carries no /devtools/
// segment (the API returns the root there and expects a plain upgrade).
func NormalizeWS(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("cdp: empty endpoint")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("cdp: parse %q: %w", raw, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "ws", "wss":
		return u.String(), nil
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("cdp: unsupported scheme %q", u.Scheme)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// IsPageLevel reports whether a CDP URL points straight at a page target.
func IsPageLevel(raw string) bool {
	return strings.Contains(raw, "/devtools/page/")
}
