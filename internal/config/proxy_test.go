package config

import (
	"strings"
	"testing"
)

func TestNormalizeProxyCountry(t *testing.T) {
	ok := map[string]string{
		"us": "us", "US": "us", "usa": "us",
		"uk": "uk", "gb": "uk", "GB": "uk",
		"id": "id", "de": "de", "nl": "nl", "ca": "ca",
		"": "", "none": "", "NONE": "", "direct": "",
	}
	for in, want := range ok {
		got, err := NormalizeProxyCountry(in)
		if err != nil {
			t.Errorf("NormalizeProxyCountry(%q): unexpected error %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeProxyCountry(%q) = %q, want %q", in, got, want)
		}
	}

	for _, bad := range []string{"xx", "zz", "mexico", "us-", "br-address"} {
		if got, err := NormalizeProxyCountry(bad); err == nil {
			t.Errorf("NormalizeProxyCountry(%q) = %q, want error", bad, got)
		}
	}
}

// TestProxyCountriesCoverRequested is the exact set asked for by the operator.
func TestProxyCountriesCoverRequested(t *testing.T) {
	for _, c := range []string{"us", "ca", "uk", "id", "de", "nl"} {
		if _, err := NormalizeProxyCountry(c); err != nil {
			t.Errorf("%s must be a valid proxy country: %v", c, err)
		}
	}
}

func TestProxyPool(t *testing.T) {
	pool, err := ProxyPool("us, ca ,uk,id,de,nl")
	if err != nil {
		t.Fatal(err)
	}
	if len(pool) != 6 {
		t.Fatalf("got %d entries, want 6: %v", len(pool), pool)
	}
	if pool[0] != "us" || pool[5] != "nl" {
		t.Errorf("order not preserved: %v", pool)
	}

	// Duplicates and aliases collapse.
	pool, err = ProxyPool("us,US,gb,uk")
	if err != nil {
		t.Fatal(err)
	}
	if len(pool) != 2 || pool[0] != "us" || pool[1] != "uk" {
		t.Errorf("dedupe failed: %v", pool)
	}

	// One bad entry rejects the whole pool rather than silently shrinking it.
	if _, err := ProxyPool("us,xx,de"); err == nil {
		t.Fatal("invalid entry must fail the pool")
	} else if !strings.Contains(err.Error(), "xx") {
		t.Errorf("error should name the bad entry: %v", err)
	}

	// Empty input is an empty pool, not an error.
	if pool, err := ProxyPool(""); err != nil || len(pool) != 0 {
		t.Errorf("empty pool: %v %v", pool, err)
	}
}

func TestPickProxyRotation(t *testing.T) {
	pool := []string{"us", "ca", "uk"}

	// Rotating: each account walks the pool and wraps around.
	want := []string{"us", "ca", "uk", "us", "ca"}
	for i, w := range want {
		if got := PickProxy(pool, i, true, "de"); got != w {
			t.Errorf("rotating index %d = %q, want %q", i, got, w)
		}
	}

	// Sticky: every account uses the first entry.
	for i := 0; i < 3; i++ {
		if got := PickProxy(pool, i, false, "de"); got != "us" {
			t.Errorf("sticky index %d = %q, want us", i, got)
		}
	}

	// No pool falls back to the single configured country.
	if got := PickProxy(nil, 5, true, "de"); got != "de" {
		t.Errorf("fallback = %q, want de", got)
	}
}

// TestPickProxyNeverEmptyWhenPoolSet guards against creating a session with no
// proxy by accident when the operator asked for rotation.
func TestPickProxyNeverEmptyWhenPoolSet(t *testing.T) {
	pool := []string{"us", "id"}
	for i := -5; i < 50; i++ {
		if got := PickProxy(pool, i, true, "ca"); got == "" {
			t.Fatalf("empty proxy at index %d", i)
		}
	}
}

func TestShuffleProxyPoolDoesNotMutate(t *testing.T) {
	orig := []string{"us", "ca", "uk", "id"}
	cp := append([]string(nil), orig...)
	_ = ShuffleProxyPool(orig, nil)
	for i := range orig {
		if orig[i] != cp[i] {
			t.Fatal("ShuffleProxyPool mutated its input")
		}
	}
}
