package signup

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Limiter counts signup attempts in a sliding window, per client address
// and in total. Only attempts it allows are recorded, so its memory is
// bounded by the total limit, however many addresses try.
type Limiter struct {
	window     time.Duration
	perAddress int
	total      int
	now        func() time.Time

	mu    sync.Mutex
	all   []time.Time
	bySrc map[string][]time.Time
}

func NewLimiter(window time.Duration, perAddress, total int) *Limiter {
	return &Limiter{window: window, perAddress: perAddress, total: total, now: time.Now, bySrc: map[string][]time.Time{}}
}

// Allow records an attempt from addr and reports whether it is within both
// limits.
func (l *Limiter) Allow(addr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	l.all = since(l.all, cutoff)
	for src, times := range l.bySrc {
		if times = since(times, cutoff); len(times) == 0 {
			delete(l.bySrc, src)
		} else {
			l.bySrc[src] = times
		}
	}
	if len(l.all) >= l.total || len(l.bySrc[addr]) >= l.perAddress {
		return false
	}
	l.all = append(l.all, now)
	l.bySrc[addr] = append(l.bySrc[addr], now)
	return true
}

// since drops the times before cutoff from a list kept in order.
func since(times []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(times) && times[i].Before(cutoff) {
		i++
	}
	return times[i:]
}

// clientAddr is the address a request came from. Behind a trusted proxy it
// is the last address in X-Forwarded-For that is not itself a trusted proxy,
// since each proxy appends the address it received the request from and
// anything to the left of that may have been written by the client.
func clientAddr(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(remote.Unmap(), trusted) {
		return host
	}
	hops := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		addr, err := netip.ParseAddr(hop)
		if err != nil {
			break
		}
		if !isTrusted(addr.Unmap(), trusted) {
			return addr.Unmap().String()
		}
	}
	return host
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
