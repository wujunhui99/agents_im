// Package cache hosts the messages context's cache adapters.
//
// Phase 1 ships the L1 (process-local LRU + per-entry TTL) adapter over the
// existing internal/localcache implementation, plus a unit test pinning its
// eviction/TTL contract. The existing group-member and relation caches keep their
// current wiring in this phase (behaviour must not change); Phase 2 moves their
// cache composition behind this seam once read paths gain caching.
package cache

import (
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/localcache"
)

// L1 is a typed, process-local LRU with a uniform TTL. A nil *L1 is valid and
// always misses, so call sites never nil-check.
type L1[V any] struct {
	inner *localcache.Cache[V]
}

// NewL1 builds an L1 adapter. ttl <= 0 disables the cache (returns nil, the
// documented rollback switch); capacity <= 0 uses localcache's default.
func NewL1[V any](ttl time.Duration, capacity int) *L1[V] {
	inner := localcache.New[V](ttl, capacity)
	if inner == nil {
		return nil
	}
	return &L1[V]{inner: inner}
}

// Enabled reports whether the cache is usable.
func (c *L1[V]) Enabled() bool { return c != nil && c.inner != nil }

// Get returns the cached value (zero value, false on miss or expiry).
func (c *L1[V]) Get(key string) (V, bool) {
	if c == nil || c.inner == nil {
		var zero V
		return zero, false
	}
	return c.inner.Get(key)
}

// Put stores a value, refreshing its TTL.
func (c *L1[V]) Put(key string, value V) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.Put(key, value)
}

// Delete drops a key.
func (c *L1[V]) Delete(key string) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.Delete(key)
}

// Len reports the tracked entry count (tests/observability only).
func (c *L1[V]) Len() int {
	if c == nil || c.inner == nil {
		return 0
	}
	return c.inner.Len()
}

// TTL exposes the effective entry lifetime.
func (c *L1[V]) TTL() time.Duration {
	if c == nil || c.inner == nil {
		return 0
	}
	return c.inner.TTL()
}
