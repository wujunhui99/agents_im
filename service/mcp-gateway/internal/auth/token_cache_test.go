package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type countingRevocation struct {
	mu     sync.Mutex
	active bool
	err    error
	calls  int
	seen   []string
}

func (c *countingRevocation) IsAccessTokenActive(_ context.Context, tokenHash string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.seen = append(c.seen, tokenHash)
	if c.err != nil {
		return false, c.err
	}
	return c.active, nil
}

func (c *countingRevocation) setActive(active bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = active
}

func (c *countingRevocation) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func TestTokenCacheHitSkipsStore(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, time.Minute, 100)

	for i := 0; i < 5; i++ {
		active, err := cache.IsAccessTokenActive(context.Background(), "hash-a")
		if err != nil || !active {
			t.Fatalf("call %d = (%v,%v)", i, active, err)
		}
	}
	if got := store.callCount(); got != 1 {
		t.Fatalf("store calls = %d, want 1 (cache hit)", got)
	}
}

func TestTokenCacheExpiresAndRechecks(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, 30*time.Second, 100)
	now := time.Unix(1000, 0)
	cache.now = func() time.Time { return now }

	if active, _ := cache.IsAccessTokenActive(context.Background(), "hash-a"); !active {
		t.Fatal("first lookup must be active")
	}
	now = now.Add(29 * time.Second)
	if _, _ = cache.IsAccessTokenActive(context.Background(), "hash-a"); store.callCount() != 1 {
		t.Fatalf("store calls = %d, want 1 before TTL", store.callCount())
	}
	now = now.Add(2 * time.Second) // past the 30s TTL
	if _, _ = cache.IsAccessTokenActive(context.Background(), "hash-a"); store.callCount() != 2 {
		t.Fatalf("store calls = %d, want 2 after TTL", store.callCount())
	}
}

// TestRevokedTokenIsRejectedAfterTTL locks the documented trade-off: a revoked
// token may still be accepted for up to TTLMillis, then must be rejected.
func TestRevokedTokenIsRejectedAfterTTL(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, 30*time.Second, 100)
	now := time.Unix(2000, 0)
	cache.now = func() time.Time { return now }

	if active, _ := cache.IsAccessTokenActive(context.Background(), "hash-a"); !active {
		t.Fatal("token must start active")
	}
	store.setActive(false) // /oauth/revoke lands in PostgreSQL
	now = now.Add(10 * time.Second)
	if active, _ := cache.IsAccessTokenActive(context.Background(), "hash-a"); !active {
		t.Fatal("revocation is allowed to lag for TTL")
	}
	now = now.Add(21 * time.Second)
	if active, err := cache.IsAccessTokenActive(context.Background(), "hash-a"); err != nil || active {
		t.Fatalf("revoked token after TTL = (%v,%v), want (false,nil)", active, err)
	}
	if got := store.callCount(); got != 2 {
		t.Fatalf("store calls = %d, want 2", got)
	}
}

func TestTokenCacheStoreErrorIsNotCached(t *testing.T) {
	store := &countingRevocation{err: errors.New("db down")}
	cache := NewCachedRevocationChecker(store, time.Minute, 100)

	if _, err := cache.IsAccessTokenActive(context.Background(), "hash-a"); err == nil {
		t.Fatal("store error must fail closed")
	}
	if cache.Len() != 0 {
		t.Fatalf("cache len = %d, a failure must not be cached", cache.Len())
	}
	store.mu.Lock()
	store.err = nil
	store.active = true
	store.mu.Unlock()
	if active, err := cache.IsAccessTokenActive(context.Background(), "hash-a"); err != nil || !active {
		t.Fatalf("recovery lookup = (%v,%v)", active, err)
	}
	if got := store.callCount(); got != 2 {
		t.Fatalf("store calls = %d, want 2", got)
	}
}

func TestTokenCacheIsBoundedLRU(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, time.Minute, 2)
	cache.now = func() time.Time { return time.Unix(3000, 0) }

	cache.IsAccessTokenActive(context.Background(), "a")
	cache.IsAccessTokenActive(context.Background(), "b")
	cache.IsAccessTokenActive(context.Background(), "a") // a is now most recent
	cache.IsAccessTokenActive(context.Background(), "c") // evicts b

	if cache.Len() != 2 {
		t.Fatalf("cache len = %d, want 2", cache.Len())
	}
	if got := store.callCount(); got != 3 {
		t.Fatalf("store calls = %d, want 3", got)
	}
	cache.IsAccessTokenActive(context.Background(), "a")
	if got := store.callCount(); got != 3 {
		t.Fatalf("a was evicted: store calls = %d", got)
	}
	cache.IsAccessTokenActive(context.Background(), "b")
	if got := store.callCount(); got != 4 {
		t.Fatalf("b should have been evicted: store calls = %d", got)
	}
}

func TestTokenCachePurgesExpiredEntries(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, 10*time.Second, 10)
	now := time.Unix(4000, 0)
	cache.now = func() time.Time { return now }

	cache.IsAccessTokenActive(context.Background(), "a")
	cache.IsAccessTokenActive(context.Background(), "b")
	if cache.Len() != 2 {
		t.Fatalf("cache len = %d", cache.Len())
	}
	now = now.Add(11 * time.Second)
	cache.IsAccessTokenActive(context.Background(), "c")
	if cache.Len() != 1 { // a and b expired, c is the only fresh entry
		t.Fatalf("cache len = %d, want 1 after purge", cache.Len())
	}
}

func TestTokenCacheDisabledIsPassThrough(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, 0, 100)
	for i := 0; i < 3; i++ {
		cache.IsAccessTokenActive(context.Background(), "hash-a")
	}
	if got := store.callCount(); got != 3 {
		t.Fatalf("store calls = %d, want 3 with cache disabled", got)
	}
}

func TestTokenCacheNilNextFailsClosed(t *testing.T) {
	cache := NewCachedRevocationChecker(nil, time.Minute, 100)
	if active, err := cache.IsAccessTokenActive(context.Background(), "hash-a"); err == nil || active {
		t.Fatalf("nil store = (%v,%v), want error", active, err)
	}
}

func TestTokenCacheConcurrentAccess(t *testing.T) {
	store := &countingRevocation{active: true}
	cache := NewCachedRevocationChecker(store, time.Hour, 100)

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				active, err := cache.IsAccessTokenActive(context.Background(), "hash-a")
				if err != nil || !active {
					t.Errorf("concurrent lookup = (%v,%v)", active, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	// Concurrent misses may all hit the store before the first result is cached;
	// the contract is that the cache stays consistent and bounded, not that only
	// one query runs under a race.
	if store.callCount() < 1 || store.callCount() > 32 {
		t.Fatalf("store calls = %d", store.callCount())
	}
	if cache.Len() != 1 {
		t.Fatalf("cache len = %d, want 1", cache.Len())
	}
}
