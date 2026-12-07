package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var timeNow = time.Now

// Limiter is an in-memory failure counter: after Max failures for a key
// within Window, Blocked(key) is true until the oldest failure ages out.
type Limiter struct {
	Max    int
	Window time.Duration

	mu   sync.Mutex
	fail map[string][]time.Time
	now  func() time.Time
}

// NewLimiter returns a limiter allowing max failures per window per key.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{Max: max, Window: window, fail: map[string][]time.Time{}, now: timeNow}
}

// prune drops aged failures for key; caller holds mu.
func (l *Limiter) prune(key string) []time.Time {
	cut := l.now().Add(-l.Window)
	ts := l.fail[key]
	i := 0
	for i < len(ts) && !ts[i].After(cut) {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.fail, key)
	} else {
		l.fail[key] = ts
	}
	return ts
}

// Blocked reports whether key has used up its failures.
func (l *Limiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key)) >= l.Max
}

// Fail records one failure for key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(key)
	l.fail[key] = append(l.fail[key], l.now())
}

// Reset clears key (after a success).
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fail, key)
}

// ClientIP returns the client address. X-Forwarded-For is honoured only when
// the direct peer is inside trusted (PA_TRUSTED_PROXIES); the right-most
// untrusted entry is used.
func ClientIP(r *http.Request, trusted []*net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	isTrusted := func(s string) bool {
		ip := net.ParseIP(strings.TrimSpace(s))
		if ip == nil {
			return false
		}
		for _, n := range trusted {
			if n.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !isTrusted(host) {
		return host
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.TrimSpace(parts[i])
		if p == "" {
			continue
		}
		if !isTrusted(p) {
			return p
		}
	}
	return host
}
