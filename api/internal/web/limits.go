package web

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// limiter allows n uses of a key in a time window. Counts live in this process,
// so with several copies of the API the real limit is that many times higher.
type limiter struct {
	n      int
	window time.Duration
	mu     sync.Mutex
	seen   map[string]*bucket
}

type bucket struct {
	used  int
	reset time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: n, window: window, seen: map[string]*bucket{}}
}

func (l *limiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.seen) > 50_000 {
		for k, b := range l.seen {
			if now.After(b.reset) {
				delete(l.seen, k)
			}
		}
	}
	b := l.seen[key]
	if b == nil || now.After(b.reset) {
		b = &bucket{reset: now.Add(l.window)}
		l.seen[key] = b
	}
	b.used++
	return b.used <= l.n
}

func (l *limiter) forget(key string) {
	l.mu.Lock()
	delete(l.seen, key)
	l.mu.Unlock()
}

var errTooMany = userError{http.StatusTooManyRequests, "Too many attempts. Wait 15 minutes and try again."}

// clientIP trusts only the last forwarded address, which our own proxy added.
func (a *App) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		if v := r.Header.Values("X-Forwarded-For"); len(v) > 0 {
			parts := strings.Split(v[len(v)-1], ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
