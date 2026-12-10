package svc

import (
	"testing"
	"time"
)

func TestFixedWindowPasswordChangeLimiter(t *testing.T) {
	limiter := NewFixedWindowPasswordChangeLimiter(10, time.Minute)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return now }

	for i := 0; i < 10; i++ {
		if !limiter.Allow("acct-1") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if limiter.Allow("acct-1") {
		t.Fatal("11th attempt in the same minute should be blocked")
	}
	// 限流按账号隔离。
	if !limiter.Allow("acct-2") {
		t.Fatal("another account must not be blocked")
	}

	// 窗口滚动后重新放行。
	now = now.Add(time.Minute)
	if !limiter.Allow("acct-1") {
		t.Fatal("attempt in the next window should be allowed")
	}
}

func TestFixedWindowPasswordChangeLimiterDefaults(t *testing.T) {
	limiter := NewFixedWindowPasswordChangeLimiter(0, 0)
	if limiter.limit != PasswordChangeLimit || limiter.window != PasswordChangeWindow {
		t.Fatalf("defaults = %d/%v, want %d/%v", limiter.limit, limiter.window, PasswordChangeLimit, PasswordChangeWindow)
	}
}
