package signup

import (
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	l := NewLimiter(time.Hour, 2, 3)
	l.now = func() time.Time { return now }

	steps := []struct {
		addr string
		want bool
	}{
		{"a", true}, {"a", true}, {"a", false}, // per address
		{"b", true}, {"c", false}, // total
	}
	for i, s := range steps {
		if got := l.Allow(s.addr); got != s.want {
			t.Errorf("step %d (%s): %v, want %v", i, s.addr, got, s.want)
		}
	}
	now = now.Add(time.Hour + time.Second)
	if !l.Allow("a") || !l.Allow("c") {
		t.Error("attempts were not forgotten after the window")
	}
	if len(l.bySrc) != 2 {
		t.Errorf("tracking %d addresses, want 2", len(l.bySrc))
	}
}

func TestClientAddr(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")}
	for _, tc := range []struct {
		remote, xff, want string
	}{
		{"192.0.2.5:1234", "", "192.0.2.5"},
		{"192.0.2.5:1234", "198.51.100.1", "192.0.2.5"},                // not a trusted proxy: header ignored
		{"10.0.0.1:1234", "198.51.100.1", "198.51.100.1"},              // trusted proxy
		{"10.0.0.1:1234", "203.0.113.9, 198.51.100.1", "198.51.100.1"}, // left of the proxy's entry is the client's own
		{"10.0.0.1:1234", "198.51.100.1, 10.0.0.1", "198.51.100.1"},
		{"10.0.0.1:1234", "", "10.0.0.1"},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := clientAddr(r, trusted); got != tc.want {
			t.Errorf("remote %s, X-Forwarded-For '%s': %s, want %s", tc.remote, tc.xff, got, tc.want)
		}
	}
}
