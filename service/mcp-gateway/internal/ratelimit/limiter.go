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
	if l == nil || l.rps <= 0 || l.burst <= 0 {
		return true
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
	return entry.limiter.AllowN(now, 1)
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
