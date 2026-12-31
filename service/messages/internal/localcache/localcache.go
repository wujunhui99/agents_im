// Package localcache is a bounded in-process LRU with a per-entry TTL.
//
// It exists to put a process-local L1 in front of messages's Redis caches
// (internal/membercache, internal/relationcache): a hot group or a hot friend
// pair is answered from this map instead of paying a Redis GET on every
// SendMessage. There is no distributed invalidation — the TTL is the
// final-consistency window, and it is deliberately short (default 1s, versus the
// 45s/60s Redis TTL).
//
// Design:
//   - Generic over the cached value, so the member cache stores []string and the
//     relation cache stores bool without boxing through interface{}.
//   - One mutex guards the map and the LRU list: lookups are a map access plus a
//     list move, no network, no goroutine.
//   - Expired entries are dropped lazily on Get (and overwritten by Put), so no
//     background sweeper runs and an idle process holds no timer.
//   - Capacity-bounded: when Put pushes the entry count over the bound, the least
//     recently used entry is evicted. That keeps memory finite under a spike of
//     unique keys even if every entry is still within its TTL.
//   - A nil *Cache is valid and always misses, so callers never nil-check.
//
// Only the standard library is used (container/list).
package localcache

import (
	"container/list"
	"sync"
	"time"
)

// DefaultCapacity bounds a caller that does not pass a capacity.
const DefaultCapacity = 10000

// Cache is a process-local LRU with a uniform TTL. It is safe for concurrent use
// and a nil *Cache is a valid, always-missing cache.
type Cache[V any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	order   *list.List // front = most recently used
	entries map[string]*list.Element
	// evicted counts LRU-bound evictions (not TTL expiries). It is exposed for
	// capacity observability: a cache that evicts steadily is undersized.
	evicted uint64
}

type entry[V any] struct {
	key       string
	value     V
	expiresAt time.Time
}

// New builds a cache whose entries live for ttl and whose size is bounded by
// capacity. ttl <= 0 returns a nil (disabled) cache; capacity <= 0 uses
// DefaultCapacity. The map is grown lazily rather than preallocated: an idle
// process should not pay for 10k buckets at startup, and the LRU bound keeps the
// steady-state size finite either way.
func New[V any](ttl time.Duration, capacity int) *Cache[V] {
	return NewWithClock[V](ttl, capacity, time.Now)
}

// NewWithClock is New with an explicit time source. Production callers use New
// (wall clock); tests use it to advance time deterministically instead of
// sleeping, and a caller that already reads a monotonic clock can share it.
func NewWithClock[V any](ttl time.Duration, capacity int, now func() time.Time) *Cache[V] {
	if ttl <= 0 {
		return nil
	}
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	if now == nil {
		now = time.Now
	}
	return &Cache[V]{
		ttl:     ttl,
		max:     capacity,
		now:     now,
		order:   list.New(),
		entries: make(map[string]*list.Element),
	}
}

// Enabled reports whether the cache is usable (a nil cache is not).
func (c *Cache[V]) Enabled() bool { return c != nil }

// TTL exposes the effective entry lifetime (0 when disabled).
func (c *Cache[V]) TTL() time.Duration {
	if c == nil {
		return 0
	}
	return c.ttl
}

// Capacity exposes the entry bound.
func (c *Cache[V]) Capacity() int {
	if c == nil {
		return 0
	}
	return c.max
}

// Evictions reports how many entries have been dropped by the LRU bound since the
// cache was created. TTL expiries are not counted: they are expected churn, while
// evictions mean the capacity is too small for the working set.
func (c *Cache[V]) Evictions() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.evicted
}

// Len reports the number of tracked entries. It counts entries that have expired
// but were not yet touched; callers use it for tests/observability only, never
// for correctness.
func (c *Cache[V]) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Get returns the live value for key. An expired entry is removed and reported as
// a miss. The returned value must be treated as read-only: when V is a slice or
// map it is the same value other callers receive.
func (c *Cache[V]) Get(key string) (V, bool) {
	var zero V
	if c == nil {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	elementValue := element.Value.(*entry[V])
	if !c.now().Before(elementValue.expiresAt) {
		c.remove(element)
		return zero, false
	}
	c.order.MoveToFront(element)
	return elementValue.value, true
}

// Put stores value under key, refreshing the TTL if the key was already present,
// and evicts the least recently used entry when the bound is exceeded.
func (c *Cache[V]) Put(key string, value V) {
	if c == nil {
		return
	}
	c.PutTTL(key, value, c.ttl)
}

// PutTTL is Put with a per-entry lifetime instead of the cache-wide TTL. It
// exists for entries whose staleness cost differs from the default: a negative
// ("not found") result is cheap to recompute and must expire fast, while a
// positive one can live for the full TTL. ttl <= 0 falls back to the cache TTL,
// so a caller cannot accidentally create an immortal entry.
func (c *Cache[V]) PutTTL(key string, value V, ttl time.Duration) {
	if c == nil {
		return
	}
	if ttl <= 0 {
		ttl = c.ttl
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	expiresAt := c.now().Add(ttl)
	if element, ok := c.entries[key]; ok {
		elementValue := element.Value.(*entry[V])
		elementValue.value = value
		elementValue.expiresAt = expiresAt
		c.order.MoveToFront(element)
		return
	}
	element := c.order.PushFront(&entry[V]{key: key, value: value, expiresAt: expiresAt})
	c.entries[key] = element
	for len(c.entries) > c.max {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.evicted++
		c.remove(oldest)
	}
}

// Delete drops key. It is a no-op when the key is absent or the cache is nil.
func (c *Cache[V]) Delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		c.remove(element)
	}
}

// remove must be called with c.mu held.
func (c *Cache[V]) remove(element *list.Element) {
	elementValue := element.Value.(*entry[V])
	delete(c.entries, elementValue.key)
	c.order.Remove(element)
}
