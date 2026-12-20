package config

import (
	"fmt"
	"math/rand"
	"strings"
)

// ProxyCountries is the set browser-use accepts for proxyCountryCode, taken
// from the v4 OpenAPI enum. Keeping the full list means a typo fails here
// instead of costing a session that falls back to the default region.
var ProxyCountries = func() map[string]struct{} {
	codes := strings.Fields(`
		ad ae af ag ai al am an ao aq ar as at au aw az ba bb bd be bf bg bh bi bj bl bm bn bo bq br bs bt bv bw by bz
		ca cc cd cf cg ch ci ck cl cm cn co cr cs cu cv cw cx cy cz de dj dk dm do dz ec ee eg eh er es et fi fj fk
		fm fo fr ga gd ge gf gg gh gi gl gm gn gp gq gr gs gt gu gw gy hk hm hn hr ht hu id ie il im in iq ir is it
		je jm jo jp ke kg kh ki km kn kp kr kw ky kz la lb lc li lk lr ls lt lu lv ly ma mc md me mf mg mh mk ml mm
		mn mo mp mq mr ms mt mu mv mw mx my mz na nc ne nf ng ni nl no np nr nu nz om pa pe pf pg ph pk pl pm pn pr
		ps pt pw py qa re ro rs ru rw sa sb sc sd se sg sh si sj sk sl sm sn so sr ss st sv sx sy sz tc td tf tg th
		tj tk tl tm tn to tr tt tv tw tz ua ug uk us uy uz va vc ve vg vi vn vu wf ws xk ye yt za zm zw
	`)
	out := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		out[c] = struct{}{}
	}
	return out
}()

// NormalizeProxyCountry validates a proxy country code.
//
// Accepts "US"/"us" and maps the usual aliases (gb/en→uk, usa→us). "none" and
// "" disable the proxy entirely.
func NormalizeProxyCountry(s string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(s))
	switch c {
	case "", "none", "off", "direct":
		return "", nil
	case "gb", "eng", "en", "britain":
		c = "uk"
	case "usa", "america":
		c = "us"
	}
	if _, ok := ProxyCountries[c]; !ok {
		return "", fmt.Errorf("unsupported proxy country %q (browser-use accepts ISO alpha-2 codes such as us, ca, uk, id, de, nl)", s)
	}
	return c, nil
}

// ProxyPool parses a rotation list like "us,ca,uk,id,de,nl".
//
// Every entry is validated up front; a bad entry aborts the whole run rather
// than silently shrinking the pool.
func ProxyPool(s string) ([]string, error) {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, raw := range parts {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		code, err := NormalizeProxyCountry(raw)
		if err != nil {
			return nil, err
		}
		if code == "" {
			continue
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	return out, nil
}

// PickProxy chooses the proxy country for one account.
//
// rotate: pick from pool (round-robin when pool is set) — a new browser session
// already gets a new IP, so rotating the pool shifts the region too.
// sticky: always use the first pool entry, so every account shares one region.
// An empty result means no proxy at all.
func PickProxy(pool []string, index int, rotate bool, fixed string) string {
	if len(pool) == 0 {
		return fixed
	}
	if !rotate {
		return pool[0]
	}
	if index < 0 {
		index = 0
	}
	return pool[index%len(pool)]
}

// ShuffleProxyPool returns a shuffled copy, used when an account should not be
// stuck to a predictable region.
func ShuffleProxyPool(pool []string, r *rand.Rand) []string {
	out := append([]string(nil), pool...)
	if r == nil {
		r = rand.New(rand.NewSource(1))
	}
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
