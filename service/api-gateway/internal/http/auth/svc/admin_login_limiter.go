package svc

import (
	"sync"
	"time"
)

// Admin login throttling: at most 10 attempts per (client IP, email) per
// minute. The fixed window is deliberately in-process, matching the removed
// human-password-change limiter: it is a cheap abuse brake, not a distributed
// quota. With N gateway replicas the effective allowance is N*10/minute.
const (
	AdminLoginLimit  = 10
	AdminLoginWindow = time.Minute
	// Reviewer password login (issue #796) uses its own limiter instance and
	// bucket namespace, separate from the administrator-password limiter.
	ReviewLoginLimit  = 10
	ReviewLoginWindow = time.Minute
)

// AdminLoginLimiter decides whether a login key may attempt authentication in
// the current window.
type AdminLoginLimiter interface {
	Allow(key string) bool
}

// FixedWindowAdminLoginLimiter counts attempts per key in a fixed wall-clock
// window. Expired buckets are pruned opportunistically so the map cannot grow
// without bound.
type FixedWindowAdminLoginLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	buckets map[string]*adminLoginBucket
}

type adminLoginBucket struct {
	start time.Time
	count int
}

// NewFixedWindowAdminLoginLimiter builds a limiter; non-positive inputs fall
// back to the package defaults so a misconfigured caller cannot disable
// throttling by accident.
func NewFixedWindowAdminLoginLimiter(limit int, window time.Duration) *FixedWindowAdminLoginLimiter {
	if limit < 1 {
		limit = AdminLoginLimit
	}
	if window <= 0 {
		window = AdminLoginWindow
	}
	return &FixedWindowAdminLoginLimiter{
		limit:   limit,
		window:  window,
		now:     time.Now,
		buckets: make(map[string]*adminLoginBucket),
	}
}

// Allow consumes one attempt for key and reports whether it is within the limit.
func (l *FixedWindowAdminLoginLimiter) Allow(key string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[key]
	if !ok || now.Before(bucket.start) || now.Sub(bucket.start) >= l.window {
		l.pruneLocked(now)
		bucket = &adminLoginBucket{start: now}
		l.buckets[key] = bucket
	}
	if bucket.count >= l.limit {
		return false
	}
	bucket.count++
	return true
}

// pruneLocked drops windows that already expired. Callers must hold l.mu.
func (l *FixedWindowAdminLoginLimiter) pruneLocked(now time.Time) {
	for key, bucket := range l.buckets {
		if now.Before(bucket.start) || now.Sub(bucket.start) >= l.window {
			delete(l.buckets, key)
		}
	}
}
