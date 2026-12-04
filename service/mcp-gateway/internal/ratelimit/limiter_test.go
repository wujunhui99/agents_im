package ratelimit

import (
	"testing"
	"time"
)

func TestAllowConsumesBurstThenRefills(t *testing.T) {
	l := New(1, 2, 100)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }

	if !l.Allow("agent", "send_message") || !l.Allow("agent", "send_message") {
		t.Fatal("first two calls must pass with burst=2")
	}
	if l.Allow("agent", "send_message") {
		t.Fatal("third immediate call must be limited")
	}
	// A different tool has its own bucket.
	if !l.Allow("agent", "pull_messages") {
		t.Fatal("per-tool buckets must be independent")
	}
	now = now.Add(2 * time.Second)
	if !l.Allow("agent", "send_message") {
		t.Fatal("bucket must refill after 2 seconds at 1 rps")
	}
}

func TestDisabledLimiterAlwaysAllows(t *testing.T) {
	l := New(0, 0, 10)
	for i := 0; i < 100; i++ {
		if !l.Allow("agent", "tool") {
			t.Fatal("disabled limiter must always allow")
		}
	}
}

func TestBucketMapIsBounded(t *testing.T) {
	l := New(1, 1, 4)
	for i := 0; i < 100; i++ {
		l.Allow(string(rune('a'+i%26)), "tool")
	}
	if l.Len() > 4 {
		t.Fatalf("bucket map grew to %d, want <= 4", l.Len())
	}
}

func TestAllowWithRetryReportsDelay(t *testing.T) {
	l := New(1, 1, 10)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }

	if allowed, retryAfter := l.AllowWithRetry("agent", "tool"); !allowed || retryAfter != 0 {
		t.Fatalf("first call = (%v,%v)", allowed, retryAfter)
	}
	allowed, retryAfter := l.AllowWithRetry("agent", "tool")
	if allowed {
		t.Fatal("second call must be limited")
	}
	if retryAfter < time.Second || retryAfter > 2*time.Second {
		t.Fatalf("retryAfter = %v, want about 1s at 1 rps", retryAfter)
	}
	now = now.Add(2 * time.Second)
	if allowed, _ := l.AllowWithRetry("agent", "tool"); !allowed {
		t.Fatal("bucket must refill")
	}
}

func TestAllowWithRetryDisabled(t *testing.T) {
	l := New(0, 0, 10)
	if allowed, retryAfter := l.AllowWithRetry("agent", "tool"); !allowed || retryAfter != 0 {
		t.Fatalf("disabled limiter = (%v,%v)", allowed, retryAfter)
	}
}
