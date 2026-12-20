package cdp

import "testing"

func TestNormalizeWS(t *testing.T) {
	cases := []struct {
		in, want string
		wantErr  bool
	}{
		{in: "https://abc.us-east-2a.cdp.browser-use.cloud", want: "wss://abc.us-east-2a.cdp.browser-use.cloud/"},
		{in: "http://127.0.0.1:9222", want: "ws://127.0.0.1:9222/"},
		{in: "ws://127.0.0.1:9222/devtools/browser/x", want: "ws://127.0.0.1:9222/devtools/browser/x"},
		{in: "wss://host/path?token=1", want: "wss://host/path?token=1"},
		{in: "  https://h/cdp  ", want: "wss://h/cdp"},
		{in: "", wantErr: true},
		{in: "ftp://x", wantErr: true},
	}
	for _, c := range cases {
		got, err := NormalizeWS(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("NormalizeWS(%q) = %q, want error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeWS(%q): unexpected error %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("NormalizeWS(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIsPageLevel(t *testing.T) {
	if !IsPageLevel("ws://h/devtools/page/ABC") {
		t.Error("expected page-level detection")
	}
	if IsPageLevel("ws://h/devtools/browser/ABC") {
		t.Error("browser-level must not report as page-level")
	}
}

func TestPendingKeyIsolation(t *testing.T) {
	// Two sessions may use the same numeric id; keys must still differ.
	a := pendingKey{session: "s1", id: 1}
	b := pendingKey{session: "s2", id: 1}
	if a == b {
		t.Fatal("pending keys from different sessions collided")
	}
}
