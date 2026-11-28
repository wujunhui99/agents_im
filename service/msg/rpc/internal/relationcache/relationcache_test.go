package relationcache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/rediscache"
)

type fakeStore struct {
	mu     sync.Mutex
	values map[string]string
	getErr error
	setErr error
	ttl    time.Duration
}

func newFakeStore() *fakeStore { return &fakeStore{values: map[string]string{}} }

func (s *fakeStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
