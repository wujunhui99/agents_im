package localcache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// fixedClock returns a controllable time source for TTL tests.
type fixedClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestCache[V any](ttl time.Duration, capacity int) (*Cache[V], *fixedClock) {
	cache := New[V](ttl, capacity)
	clock := &fixedClock{now: time.Unix(1700000000, 0)}
	cache.now = clock.Now
	return cache, clock
}

func TestGetPutRoundTrip(t *testing.T) {
	cache, _ := newTestCache[[]string](time.Second, 4)
	if _, ok := cache.Get("grp_1"); ok {
		t.Fatal("empty cache must miss")
	}
	cache.Put("grp_1", []string{"usr_a", "usr_b"})
	members, ok := cache.Get("grp_1")
	if !ok {
		t.Fatal("warm cache must hit")
	}
	if len(members) != 2 || members[0] != "usr_a" || members[1] != "usr_b" {
		t.Fatalf("cached members = %v", members)
	}
	if got := cache.Len(); got != 1 {
		t.Fatalf("Len() = %d, want 1", got)
	}
}

func TestZeroTTLDisablesCache(t *testing.T) {
	for _, ttl := range []time.Duration{0, -time.Second} {
		if cache := New[string](ttl, 10); cache != nil {
			t.Fatalf("ttl=%s must yield a nil (disabled) cache, got %#v", ttl, cache)
		}
	}
}

func TestNilCacheIsSafe(t *testing.T) {
	var cache *Cache[bool]
	if cache.Enabled() {
		t.Fatal("nil cache must report disabled")
	}
	if got := cache.TTL(); got != 0 {
		t.Fatalf("nil TTL() = %s, want 0", got)
	}
	if got := cache.Capacity(); got != 0 {
		t.Fatalf("nil Capacity() = %d, want 0", got)
	}
	if got := cache.Len(); got != 0 {
		t.Fatalf("nil Len() = %d, want 0", got)
	}
	if _, ok := cache.Get("k"); ok {
		t.Fatal("nil cache must miss")
	}
	cache.Put("k", true)
	cache.Delete("k")
}

func TestCapacityDefaults(t *testing.T) {
	cache := New[string](time.Second, 0)
	if got, want := cache.Capacity(), DefaultCapacity; got != want {
		t.Fatalf("Capacity() = %d, want %d", got, want)
	}
	cache = New[string](time.Second, -5)
	if got, want := cache.Capacity(), DefaultCapacity; got != want {
		t.Fatalf("Capacity() = %d, want %d", got, want)
	}
}

// TestExpiredEntryIsMiss covers the TTL contract: at exactly expiresAt the entry
// is already stale, and a stale lookup also drops it so a later Put starts fresh.
func TestExpiredEntryIsMiss(t *testing.T) {
	cache, clock := newTestCache[bool](time.Second, 4)
	cache.Put("pair", true)

	clock.Advance(999 * time.Millisecond)
	if _, ok := cache.Get("pair"); !ok {
		t.Fatal("entry must still be live just before the TTL")
	}
	clock.Advance(time.Millisecond)
	if _, ok := cache.Get("pair"); ok {
		t.Fatal("entry must miss at expiresAt")
	}
	if got := cache.Len(); got != 0 {
		t.Fatalf("expired entry was not removed: Len() = %d", got)
	}
}

func TestPutRefreshesTTL(t *testing.T) {
	cache, clock := newTestCache[bool](time.Second, 4)
	cache.Put("pair", true)
	clock.Advance(800 * time.Millisecond)
	cache.Put("pair", true)
	clock.Advance(800 * time.Millisecond)
	if _, ok := cache.Get("pair"); !ok {
		t.Fatal("Put must refresh the TTL of an existing key")
	}
}

// TestLRUEviction proves the bound holds and that the least recently *used* entry
// (not merely the oldest insert) is the one evicted.
func TestLRUEviction(t *testing.T) {
	cache, _ := newTestCache[string](time.Minute, 2)
	cache.Put("a", "a")
	cache.Put("b", "b")

	// Touch a so b becomes the least recently used entry.
	if _, ok := cache.Get("a"); !ok {
		t.Fatal("a must be present")
	}
	cache.Put("c", "c")

	if _, ok := cache.Get("b"); ok {
		t.Fatal("b must have been evicted as the LRU entry")
	}
	for _, key := range []string{"a", "c"} {
		if _, ok := cache.Get(key); !ok {
			t.Fatalf("%q must survive eviction", key)
		}
	}
	if got := cache.Len(); got != 2 {
		t.Fatalf("Len() = %d, want the bound 2", got)
	}
}

func TestEvictionKeepsBoundAcrossManyKeys(t *testing.T) {
	cache, _ := newTestCache[int](time.Minute, 8)
	for i := 0; i < 100; i++ {
		cache.Put(fmt.Sprintf("k%d", i), i)
		if got := cache.Len(); got > 8 {
			t.Fatalf("Len() = %d after %d puts, want <= 8", got, i+1)
		}
	}
	if _, ok := cache.Get("k0"); ok {
		t.Fatal("the oldest key must have been evicted")
	}
	if _, ok := cache.Get("k99"); !ok {
		t.Fatal("the newest key must be present")
	}
}

func TestDelete(t *testing.T) {
	cache, _ := newTestCache[string](time.Minute, 4)
	cache.Put("k", "v")
	cache.Delete("k")
	if _, ok := cache.Get("k"); ok {
		t.Fatal("Delete must drop the entry")
	}
	cache.Delete("absent") // must not panic
	if got := cache.Len(); got != 0 {
		t.Fatalf("Len() = %d, want 0", got)
	}
}

// TestConcurrentAccess is the -race guard: readers and writers share one cache
// while entries expire and the bound forces evictions.
func TestConcurrentAccess(t *testing.T) {
	cache := New[int](2*time.Millisecond, 16)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				key := fmt.Sprintf("k%d", (worker*7+i)%32)
				cache.Put(key, i)
				if value, ok := cache.Get(key); ok && value < 0 {
					t.Errorf("unexpected negative value %d", value)
				}
				cache.Delete(fmt.Sprintf("k%d", (worker*11+i)%32))
				if got := cache.Len(); got > 16 {
					t.Errorf("Len() = %d exceeds the bound", got)
				}
			}
		}(worker)
	}
	wg.Wait()
}

// TestPutTTLExpiresIndependentlyOfCacheTTL covers the per-entry lifetime used by
// the public-map negative cache: a short-lived value in a long-lived cache.
func TestPutTTLExpiresIndependentlyOfCacheTTL(t *testing.T) {
	cache, clock := newTestCache[string](10*time.Minute, 4)
	cache.PutTTL("hit", "public", time.Minute)
	cache.PutTTL("negative", "", 30*time.Second)

	clock.Advance(31 * time.Second)
	if _, ok := cache.Get("negative"); ok {
		t.Fatal("a 30s entry must be gone after 31s, even though the cache TTL is 10min")
	}
	if value, ok := cache.Get("hit"); !ok || value != "public" {
		t.Fatalf("the 1min entry must still be live at 31s, got %q/%v", value, ok)
	}

	clock.Advance(30 * time.Second) // 61s total
	if _, ok := cache.Get("hit"); ok {
		t.Fatal("the 1min entry must expire at its own TTL")
	}
}

// TestPutTTLNonPositiveUsesCacheTTL guards the "no immortal entries" fallback.
func TestPutTTLNonPositiveUsesCacheTTL(t *testing.T) {
	cache, clock := newTestCache[bool](time.Minute, 4)
	cache.PutTTL("k", true, 0)
	clock.Advance(59 * time.Second)
	if _, ok := cache.Get("k"); !ok {
		t.Fatal("ttl<=0 must fall back to the cache TTL")
	}
	clock.Advance(2 * time.Second)
	if _, ok := cache.Get("k"); ok {
		t.Fatal("fallback entry must expire with the cache TTL")
	}
}

// TestNewWithClockInjection proves NewWithClock is the single time source for
// the cache (the publicmap cache tests rely on it).
func TestNewWithClockInjection(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cache := NewWithClock[string](time.Second, 2, func() time.Time { return now })
	cache.Put("k", "v")
	if _, ok := cache.Get("k"); !ok {
		t.Fatal("entry must be live at the injected time")
	}
	now = now.Add(time.Second)
	if _, ok := cache.Get("k"); ok {
		t.Fatal("entry must expire when the injected clock advances")
	}
}

// TestEvictionsCountsCapacityDropsOnly pins the eviction metric semantics: TTL
// expiry is churn, only LRU-bound drops are capacity pressure.
func TestEvictionsCountsCapacityDropsOnly(t *testing.T) {
	cache, clock := newTestCache[int](time.Minute, 2)
	cache.Put("a", 1)
	cache.Put("b", 2)
	if got := cache.Evictions(); got != 0 {
		t.Fatalf("Evictions() = %d before the bound is exceeded", got)
	}
	cache.Put("c", 3)
	if got := cache.Evictions(); got != 1 {
		t.Fatalf("Evictions() = %d after one capacity drop, want 1", got)
	}
	// A TTL expiry removes an entry too, but must not be reported as an eviction.
	clock.Advance(2 * time.Minute)
	if _, ok := cache.Get("c"); ok {
		t.Fatal("entry must have expired")
	}
	if got := cache.Evictions(); got != 1 {
		t.Fatalf("Evictions() = %d after a TTL expiry, want 1", got)
	}
}
