package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gosopds/internal/auth"
)

func TestAttemptLimiter(t *testing.T) {
	l := newAttemptLimiter(3, 15*time.Minute)
	base := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return base }
	key := "192.0.2.1"
	l.fail(key)
	l.fail(key)
	if l.blocked(key) {
		t.Fatal("blocked before reaching limit")
	}
	l.fail(key)
	if !l.blocked(key) {
		t.Fatal("not blocked at limit")
	}
	l.reset(key)
	if l.blocked(key) {
		t.Fatal("blocked after reset")
	}
	for i := 0; i < 3; i++ {
		l.fail(key)
	}
	base = base.Add(15 * time.Minute)
	if l.blocked(key) {
		t.Fatal("blocked after window expiry")
	}
	l.fail(key)
	if l.blocked(key) {
		t.Fatal("blocked with a single failure in a new window")
	}
	other := "198.51.100.7"
	l.fail(other)
	l.fail(other)
	l.fail(other)
	if !l.blocked(other) {
		t.Fatal("per-key isolation broken")
	}
	if l.blocked(key) {
		t.Fatal("failure for other key affected first key")
	}
}

func TestClientIP(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/login", nil)
	req.RemoteAddr = "203.0.113.9:5555"
	if ip := clientIP(req); ip != "203.0.113.9" {
		t.Fatalf("clientIP = %q", ip)
	}
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.9")
	if ip := clientIP(req); ip != "198.51.100.1" {
		t.Fatalf("clientIP xff = %q", ip)
	}
}

func TestLoginRateLimited(t *testing.T) {
	st, srv := seedStore(t)
	if _, err := auth.EnsureUser(st, "admin", "secret1", true); err != nil {
		t.Fatal(err)
	}
	srv.loginLimiter.limit = 3
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		w := httptest.NewRecorder()
		newMux(srv).ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: code = %d, want 401", i, w.Code)
		}
	}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("code = %d, want 429", w.Code)
	}
	srv.loginLimiter.reset(clientIP(req))
	w = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"secret1"}`))
	newMux(srv).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d after reset, want 200", w.Code)
	}
}
