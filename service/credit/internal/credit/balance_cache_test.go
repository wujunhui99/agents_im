package credit

import (
	"testing"
	"time"
)

func testCache(now time.Time) *balanceCache {
	cache := newBalanceCache()
	cache.now = func() time.Time { return now }
	return cache
}

func TestBalanceCacheTTLAndDelete(t *testing.T) {
	now := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	cache := testCache(now)
	key := balanceCacheKey("user", "hum_test", "USD")
	account := Account{OwnerType: "user", OwnerID: "hum_test", Currency: "USD", Available: "10.0000"}

	cache.put(key, account)
	if _, ok := cache.get(key); !ok {
		t.Fatal("a fresh entry must be readable")
	}

	// Advance past the TTL without touching the clock function.
	cache.now = func() time.Time { return now.Add(balanceSnapshotTTL + time.Millisecond) }
	if _, ok := cache.get(key); ok {
		t.Fatal("an entry older than the TTL must not be served")
	}

	cache.now = func() time.Time { return now }
	cache.put(key, account)
	cache.delete(key)
	if _, ok := cache.get(key); ok {
		t.Fatal("delete must drop the entry")
	}
}

func TestBalanceCacheStopsAtNextExpiry(t *testing.T) {
	now := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	cache := testCache(now)
	key := balanceCacheKey("user", "hum_expiring", "USD")
	nextExpiry := now.Add(500 * time.Millisecond)
	account := Account{OwnerType: "user", OwnerID: "hum_expiring", Currency: "USD", Available: "5.0000", NextExpiryAt: &nextExpiry}

	cache.put(key, account)
	if _, ok := cache.get(key); !ok {
		t.Fatal("an entry before next_expiry_at must be readable")
	}
	cache.now = func() time.Time { return nextExpiry.Add(time.Millisecond) }
	if _, ok := cache.get(key); ok {
		t.Fatal("a cached balance must never outlive next_expiry_at")
	}

	// An account whose expiry is already due is never cached: the next read has
	// to go through the lazy-expiry transaction.
	past := now.Add(-time.Minute)
	cache.now = func() time.Time { return now }
	cache.put(key, Account{OwnerType: "user", OwnerID: "hum_expiring", Currency: "USD", NextExpiryAt: &past})
	if _, ok := cache.get(key); ok {
		t.Fatal("a snapshot past next_expiry_at must not be stored")
	}
}

func TestBalanceCacheGenerationRejectsStaleFill(t *testing.T) {
	now := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	cache := testCache(now)
	key := balanceCacheKey("user", "hum_race", "USD")

	generation := cache.generationBeforeRead()
	// A write commits between the read and the cache fill.
	cache.delete(key)
	cache.putIfGeneration(key, Account{Available: "1.0000"}, generation)
	if _, ok := cache.get(key); ok {
		t.Fatal("a fill that started before an invalidation must not be cached")
	}

	// A fill with the current generation is accepted.
	generation = cache.generationBeforeRead()
	cache.putIfGeneration(key, Account{Available: "2.0000"}, generation)
	account, ok := cache.get(key)
	if !ok || account.Available != "2.0000" {
		t.Fatalf("current-generation fill not cached: %+v ok=%v", account, ok)
	}
}

func TestBalanceCacheBoundsEntries(t *testing.T) {
	now := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	cache := testCache(now)
	cache.max = 2

	cache.put(balanceCacheKey("user", "hum_a", "USD"), Account{Available: "1.0000"})
	cache.put(balanceCacheKey("user", "hum_b", "USD"), Account{Available: "1.0000"})
	cache.put(balanceCacheKey("user", "hum_c", "USD"), Account{Available: "1.0000"})
	if len(cache.entries) != 2 {
		t.Fatalf("cache size = %d, want 2", len(cache.entries))
	}

	// Expired entries are the first thing eviction reclaims, so a live entry
	// survives when the cache is full of dead ones.
	cache.now = func() time.Time { return now.Add(balanceSnapshotTTL + time.Millisecond) }
	cache.evictLocked(cache.now())
	if len(cache.entries) != 0 {
		t.Fatalf("expired entries were not evicted: %d", len(cache.entries))
	}
}
