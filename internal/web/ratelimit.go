package web

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type limiterEntry struct {
	count int
	since time.Time
}

type attemptLimiter struct {
	mu       sync.Mutex
	failures map[string]limiterEntry
	limit    int
	window   time.Duration
	now      func() time.Time
}

func newAttemptLimiter(limit int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{
		failures: map[string]limiterEntry{},
		limit:    limit,
		window:   window,
		now:      time.Now,
	}
}

func (l *attemptLimiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.failures[key]
	if !ok || l.now().Sub(e.since) >= l.window {
		return false
	}
	return e.count >= l.limit
}

func (l *attemptLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e, ok := l.failures[key]
	if !ok || now.Sub(e.since) >= l.window {
		e = limiterEntry{count: 1, since: now}
	} else {
		e.count++
	}
	l.failures[key] = e
	if len(l.failures) > 4096 {
		for k, e := range l.failures {
			if now.Sub(e.since) >= l.window {
				delete(l.failures, k)
			}
		}
	}
}

func (l *attemptLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
