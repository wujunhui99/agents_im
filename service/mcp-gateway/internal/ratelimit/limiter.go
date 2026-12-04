// Package ratelimit is the per (agent, tool) token bucket of the MCP gateway.
//
// In-process by design (single replica, no Redis dependency on the hot path).
// Buckets are bounded: when the map reaches MaxBuckets the oldest half is
// dropped, which at worst allows one extra burst for those agents.
package ratelimit

import (
	"sort"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter is a bounded map of token buckets keyed by agent + tool.
type Limiter struct {
	mu         sync.Mutex
	buckets    map[string]*bucket
	rps        rate.Limit
	burst      int
	maxBuckets int
	now        func() time.Time
}

type bucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// New builds a limiter. rps <= 0 or burst <= 0 disables limiting (Allow always
// true) so tests and configs can opt out explicitly.
func New(rps float64, burst, maxBuckets int) *Limiter {
	if maxBuckets <= 0 {
		maxBuckets = 10000
	}
	return &Limiter{
		buckets:    make(map[string]*bucket),
		rps:        rate.Limit(rps),
		burst:      burst,
		maxBuckets: maxBuckets,
		now:        time.Now,
	}
}

// Allow consumes one token for (agentID, tool). It never blocks.
func (l *Limiter) Allow(agentID, tool string) bool {
	allowed, _ := l.AllowWithRetry(agentID, tool)
	return allowed
}

// AllowWithRetry consumes one token and, when the bucket is empty, reports how
// long the caller should wait before retrying. The duration is rounded up to a
// whole second by the caller for the Retry-After header.
func (l *Limiter) AllowWithRetry(agentID, tool string) (bool, time.Duration) {
	if l == nil || l.rps <= 0 || l.burst <= 0 {
		return true, 0
	}
	key := agentID + "\x00" + tool
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxBuckets {
			l.evictOldestLocked()
		}
		entry = &bucket{limiter: rate.NewLimiter(l.rps, l.burst)}
		l.buckets[key] = entry
	}
	entry.lastSeen = now
	if entry.limiter.AllowN(now, 1) {
		return true, 0
	}
	return false, l.retryAfterLocked(entry, now)
}

// retryAfterLocked estimates the time until one token is available again:
// (1 - tokens) / rps, at least one second so clients do not hot-loop.
func (l *Limiter) retryAfterLocked(entry *bucket, now time.Time) time.Duration {
	tokens := entry.limiter.TokensAt(now)
	need := 1 - tokens
	if need <= 0 {
		return time.Second
	}
	delay := time.Duration(float64(need) / float64(l.rps) * float64(time.Second))
	if delay < time.Second {
		delay = time.Second
	}
	return delay
}

// Len reports the current bucket count (tests/metrics).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

func (l *Limiter) evictOldestLocked() {
	drop := len(l.buckets) / 2
	if drop == 0 {
		return
	}
	type pair struct {
		key      string
		lastSeen time.Time
	}
	pairs := make([]pair, 0, len(l.buckets))
	for key, entry := range l.buckets {
		pairs = append(pairs, pair{key: key, lastSeen: entry.lastSeen})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].lastSeen.Before(pairs[j].lastSeen) })
	for i := 0; i < drop && i < len(pairs); i++ {
		delete(l.buckets, pairs[i].key)
	}
}
