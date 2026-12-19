package svc

import (
	"sync"
	"time"
)

// Password change throttling: 10 attempts per account per minute. The fixed
// window is deliberately in-process, matching routes.LimiterStore: it is a
// cheap abuse brake, not a distributed quota. With N gateway replicas the
// effective allowance is N*10/minute.
const (
	PasswordChangeLimit  = 10
	PasswordChangeWindow = time.Minute
)

// PasswordChangeLimiter decides whether an account may attempt another
// password change in the current window.
type PasswordChangeLimiter interface {
	Allow(accountID string) bool
}

// FixedWindowPasswordChangeLimiter counts attempts per account in a fixed
// wall-clock window. Expired buckets are pruned opportunistically so the map
// cannot grow without bound.
type FixedWindowPasswordChangeLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	buckets map[string]*passwordChangeBucket
}

type passwordChangeBucket struct {
	start time.Time
	count int
}

// NewFixedWindowPasswordChangeLimiter builds a limiter; non-positive inputs
// fall back to the package defaults so a misconfigured caller cannot disable
// throttling by accident.
func NewFixedWindowPasswordChangeLimiter(limit int, window time.Duration) *FixedWindowPasswordChangeLimiter {
	if limit < 1 {
		limit = PasswordChangeLimit
	}
	if window <= 0 {
		window = PasswordChangeWindow
	}
	return &FixedWindowPasswordChangeLimiter{
		limit:   limit,
		window:  window,
		now:     time.Now,
		buckets: make(map[string]*passwordChangeBucket),
	}
}

// Allow consumes one attempt for accountID and reports whether it is within
// the limit.
func (l *FixedWindowPasswordChangeLimiter) Allow(accountID string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[accountID]
	if !ok || now.Before(bucket.start) || now.Sub(bucket.start) >= l.window {
		l.pruneLocked(now)
		bucket = &passwordChangeBucket{start: now}
		l.buckets[accountID] = bucket
	}
	if bucket.count >= l.limit {
		return false
	}
	bucket.count++
	return true
}

// pruneLocked drops windows that already expired. Callers must hold l.mu.
func (l *FixedWindowPasswordChangeLimiter) pruneLocked(now time.Time) {
	for key, bucket := range l.buckets {
		if now.Before(bucket.start) || now.Sub(bucket.start) >= l.window {
			delete(l.buckets, key)
		}
	}
}
