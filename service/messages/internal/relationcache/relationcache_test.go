package relationcache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/rediscache"
)

type fakeStore struct {
	mu     sync.Mutex
	values map[string]string
	gets   int
	sets   int
	getErr error
	setErr error
	ttl    time.Duration
}

func newFakeStore() *fakeStore { return &fakeStore{values: map[string]string{}} }

func (s *fakeStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if s.getErr != nil {
		return "", s.getErr
	}
	value, ok := s.values[key]
	if !ok {
		return "", rediscache.ErrMiss
	}
	return value, nil
}

func (s *fakeStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	if s.setErr != nil {
		return s.setErr
	}
	s.ttl = ttl
	s.values[key] = value
	return nil
}

func (s *fakeStore) Del(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.values, key)
	}
	return nil
}

// TestKeyIsOrderIndependent is the contract from #704 P0-3: both directions of a
// pair share one entry keyed min/max.
func TestKeyIsOrderIndependent(t *testing.T) {
	cache := New(newFakeStore(), "", 0)
	ab := cache.Key("usr_alice", "usr_bob")
	ba := cache.Key("usr_bob", "usr_alice")
	if ab != ba {
		t.Fatalf("pair key is direction dependent: %q vs %q", ab, ba)
	}
	if want := "agents_im:relation:usr_alice:usr_bob"; ab != want {
		t.Fatalf("key = %q, want %q", ab, want)
	}
}

func TestTTLDefaultAndClamp(t *testing.T) {
	if got, want := New(newFakeStore(), "", 0).TTL(), DefaultTTL; got != want {
		t.Fatalf("default ttl = %s, want %s", got, want)
	}
	if got, want := New(newFakeStore(), "", time.Second).TTL(), MinTTL; got != want {
		t.Fatalf("clamped low ttl = %s, want %s", got, want)
	}
	if got, want := New(newFakeStore(), "", time.Hour).TTL(), MaxTTL; got != want {
		t.Fatalf("clamped high ttl = %s, want %s", got, want)
	}
}

// TestCachesBothAnswers proves negative caching works: "not friends" is cached as
// "0" and read back as a hit (false, true), so a stranger's retries do not hammer
// friends-rpc either.
func TestCachesBothAnswers(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	ctx := context.Background()

	if _, ok := cache.Get(ctx, "usr_alice", "usr_bob"); ok {
		t.Fatal("cold cache must miss")
	}

	cache.Set(ctx, "usr_alice", "usr_bob", true)
	if got := store.values["agents_im:relation:usr_alice:usr_bob"]; got != "1" {
		t.Fatalf("friend value = %q, want \"1\"", got)
	}
	if friends, ok := cache.Get(ctx, "usr_bob", "usr_alice"); !ok || !friends {
		t.Fatalf("friend hit = (%v,%v), want (true,true)", friends, ok)
	}

	cache.Set(ctx, "usr_alice", "usr_carol", false)
	if got := store.values["agents_im:relation:usr_alice:usr_carol"]; got != "0" {
		t.Fatalf("non-friend value = %q, want \"0\"", got)
	}
	if friends, ok := cache.Get(ctx, "usr_alice", "usr_carol"); !ok || friends {
		t.Fatalf("non-friend hit = (%v,%v), want (false,true)", friends, ok)
	}
	if store.ttl != DefaultTTL {
		t.Fatalf("ttl = %s, want %s", store.ttl, DefaultTTL)
	}
}

func TestBackendErrorIsFailOpenMiss(t *testing.T) {
	store := newFakeStore()
	store.getErr = errors.New("redis: connection refused")
	cache := New(store, "", 0)
	if _, ok := cache.Get(context.Background(), "usr_alice", "usr_bob"); ok {
		t.Fatal("a backend error must be a miss so the caller falls back to friends-rpc")
	}
}

func TestUnexpectedValueIsMiss(t *testing.T) {
	store := newFakeStore()
	store.values["agents_im:relation:usr_alice:usr_bob"] = "yes"
	cache := New(store, "", 0)
	if _, ok := cache.Get(context.Background(), "usr_alice", "usr_bob"); ok {
		t.Fatal("an unexpected value must be a miss")
	}
}

func TestNilCacheIsSafe(t *testing.T) {
	var cache *Cache
	if cache.Enabled() {
		t.Fatal("nil cache must be disabled")
	}
	if _, ok := cache.Get(context.Background(), "usr_a", "usr_b"); ok {
		t.Fatal("nil cache must miss")
	}
	cache.Set(context.Background(), "usr_a", "usr_b", true)
	cache.Invalidate(context.Background(), "usr_a", "usr_b")
}

func TestInvalidateDropsEntry(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	ctx := context.Background()
	cache.Set(ctx, "usr_alice", "usr_bob", true)
	cache.Invalidate(ctx, "usr_bob", "usr_alice")
	if _, ok := cache.Get(ctx, "usr_alice", "usr_bob"); ok {
		t.Fatal("expected a miss after invalidate")
	}
}

// --- L1 (process-local) coverage -------------------------------------------

// TestLocalCacheSkipsRedisForFriend: a warm positive relation is answered without
// touching Redis.
func TestLocalCacheSkipsRedisForFriend(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 16))
	ctx := context.Background()

	cache.Set(ctx, "usr_alice", "usr_bob", true)
	for i := 0; i < 10; i++ {
		if friends, ok := cache.Get(ctx, "usr_bob", "usr_alice"); !ok || !friends {
			t.Fatalf("lookup %d = (%v,%v), want (true,true)", i, friends, ok)
		}
	}
	if store.gets != 0 {
		t.Fatalf("L1 hits issued %d Redis GETs, want 0", store.gets)
	}
}

// TestLocalCacheDoesNotCacheNonFriend pins the positive-only rule: a "not
// friends" answer is never stored in L1, so it keeps going to Redis (which does
// cache it as "0").
func TestLocalCacheDoesNotCacheNonFriend(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 16))
	ctx := context.Background()

	cache.Set(ctx, "usr_alice", "usr_bob", false)
	if cache.local.Len() != 0 {
		t.Fatal("a negative relation must not be written to L1")
	}
	for i := 0; i < 3; i++ {
		friends, ok := cache.Get(ctx, "usr_alice", "usr_bob")
		if !ok || friends {
			t.Fatalf("lookup %d = (%v,%v), want (false,true)", i, friends, ok)
		}
	}
	if store.gets != 3 {
		t.Fatalf("negative lookups hit Redis %d times, want 3 (never served by L1)", store.gets)
	}
}

func TestLocalCacheDisabledByDefault(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	if cache.local != nil {
		t.Fatal("L1 must be disabled unless WithLocalCache is passed")
	}
	ctx := context.Background()
	cache.Set(ctx, "usr_alice", "usr_bob", true)
	if _, ok := cache.Get(ctx, "usr_alice", "usr_bob"); !ok {
		t.Fatal("expected a Redis hit")
	}
	if store.gets != 1 {
		t.Fatalf("Redis GETs = %d, want 1", store.gets)
	}
}

func TestLocalCacheTTLExpiryReturnsToRedis(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(20*time.Millisecond, 16))
	ctx := context.Background()

	cache.Set(ctx, "usr_alice", "usr_bob", true)
	if friends, ok := cache.Get(ctx, "usr_alice", "usr_bob"); !ok || !friends {
		t.Fatalf("warm lookup = (%v,%v), want (true,true)", friends, ok)
	}
	if store.gets != 0 {
		t.Fatalf("warm L1 GETs = %d, want 0", store.gets)
	}
	time.Sleep(60 * time.Millisecond)
	if friends, ok := cache.Get(ctx, "usr_alice", "usr_bob"); !ok || !friends {
		t.Fatalf("post-expiry lookup = (%v,%v), want (true,true)", friends, ok)
	}
	if store.gets != 1 {
		t.Fatalf("post-expiry Redis GETs = %d, want 1", store.gets)
	}
}

func TestLocalCacheCapacityEviction(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 2))
	ctx := context.Background()

	cache.Set(ctx, "usr_1", "usr_2", true)
	cache.Set(ctx, "usr_1", "usr_3", true)
	if _, ok := cache.Get(ctx, "usr_1", "usr_2"); !ok { // touch usr_1/usr_2
		t.Fatal("expected an L1 hit")
	}
	cache.Set(ctx, "usr_1", "usr_4", true) // evicts usr_1/usr_3

	if _, ok := cache.local.Get(pairKey("usr_1", "usr_3")); ok {
		t.Fatal("usr_1/usr_3 must have been evicted as the LRU entry")
	}
	if _, ok := cache.local.Get(pairKey("usr_1", "usr_2")); !ok {
		t.Fatal("the recently used pair must survive")
	}
	if store.gets != 0 {
		t.Fatalf("eviction test issued %d Redis GETs, want 0", store.gets)
	}
}

func TestLocalCacheInvalidateDropsBothLayers(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 16))
	ctx := context.Background()

	cache.Set(ctx, "usr_alice", "usr_bob", true)
	if _, ok := cache.Get(ctx, "usr_alice", "usr_bob"); !ok {
		t.Fatal("expected an L1 hit")
	}
	cache.Invalidate(ctx, "usr_bob", "usr_alice")
	if cache.local.Len() != 0 {
		t.Fatal("Invalidate must drop the L1 entry")
	}
	if _, ok := cache.Get(ctx, "usr_alice", "usr_bob"); ok {
		t.Fatal("expected a miss after invalidate")
	}
}

func TestLocalCacheConcurrentAccess(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(2*time.Millisecond, 8))
	ctx := context.Background()
	cache.Set(ctx, "usr_alice", "usr_bob", true)

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				userB := "usr_" + string(rune('a'+(worker*3+i)%16))
				cache.Set(ctx, "usr_alice", userB, true)
				// No hit assertion: another worker may invalidate/expire the pair.
				_, _ = cache.Get(ctx, "usr_alice", userB)
				if i%5 == 0 {
					cache.Invalidate(ctx, "usr_alice", userB)
				}
			}
		}(worker)
	}
	wg.Wait()
}
