package svc

import (
	"testing"
	"time"
)

func TestFixedWindowAdminLoginLimiter(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	limiter := NewFixedWindowAdminLoginLimiter(2, time.Minute)
	limiter.now = func() time.Time { return now }

	if !limiter.Allow("203.0.113.7|admin@agenticim.xyz") {
		t.Fatal("first attempt should be allowed")
	}
	if !limiter.Allow("203.0.113.7|admin@agenticim.xyz") {
		t.Fatal("second attempt should be allowed")
	}
	if limiter.Allow("203.0.113.7|admin@agenticim.xyz") {
		t.Fatal("third attempt in the same window should be denied")
	}
	if !limiter.Allow("203.0.113.8|admin@agenticim.xyz") {
		t.Fatal("another client IP should have its own bucket")
	}

	now = now.Add(time.Minute)
	if !limiter.Allow("203.0.113.7|admin@agenticim.xyz") {
		t.Fatal("attempt in the next window should be allowed")
	}
}
