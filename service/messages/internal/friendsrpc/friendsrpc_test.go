package friendsrpc

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/rediscache"
	"github.com/wujunhui99/agents_im/service/messages/internal/relationcache"
)

// countingChecker is a FriendshipChecker that counts friends-rpc calls.
type countingChecker struct {
	mu      sync.Mutex
	friends bool
	err     error
	calls   int
}

func (c *countingChecker) AreFriends(_ context.Context, _, _ string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.err != nil {
		return false, c.err
	}
	return c.friends, nil
}

func (c *countingChecker) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// countingStore is an in-memory rediscache.Store with call counters.
type countingStore struct {
	mu     sync.Mutex
	values map[string]string
	gets   int
	sets   int
}

func newCountingStore() *countingStore {
	return &countingStore{values: map[string]string{}}
}

func (s *countingStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	value, ok := s.values[key]
	if !ok {
		return "", rediscache.ErrMiss
	}
	return value, nil
}

func (s *countingStore) Set(_ context.Context, key, value string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	s.values[key] = value
	return nil
}

func (s *countingStore) Del(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.values, key)
	}
	return nil
}

func (s *countingStore) counts() (gets, sets int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, s.sets
}

// TestCachedCheckerServedByL1WithoutRPC is the relation L1 contract: after the
// first friends-rpc call, repeated sends for a hot pair hit neither Redis nor
// friends-rpc.
func TestCachedCheckerServedByL1WithoutRPC(t *testing.T) {
	store := newCountingStore()
	checker := &countingChecker{friends: true}
	cached := NewCachedChecker(checker, relationcache.New(store, "", 0, relationcache.WithLocalCache(time.Minute, 16)))
	ctx := context.Background()

	if friends, err := cached.AreFriends(ctx, "usr_alice", "usr_bob"); err != nil || !friends {
		t.Fatalf("cold AreFriends = (%v,%v), want (true,nil)", friends, err)
	}
	if got := checker.callCount(); got != 1 {
		t.Fatalf("friends-rpc calls = %d, want 1", got)
	}
	if gets, sets := store.counts(); gets != 1 || sets != 1 {
		t.Fatalf("cold redis traffic = %d GET / %d SET, want 1 / 1", gets, sets)
	}

	for i := 0; i < 10; i++ {
		if friends, err := cached.AreFriends(ctx, "usr_bob", "usr_alice"); err != nil || !friends {
			t.Fatalf("warm AreFriends = (%v,%v), want (true,nil)", friends, err)
		}
	}
	if got := checker.callCount(); got != 1 {
		t.Fatalf("friends-rpc calls after warm reads = %d, want 1", got)
	}
	if gets, _ := store.counts(); gets != 1 {
		t.Fatalf("warm L1 reads issued Redis GETs, total = %d, want the single cold GET", gets)
	}
}

// TestCachedCheckerDoesNotCacheErrors: a friends-rpc failure must surface and
// must never be remembered by either layer.
func TestCachedCheckerDoesNotCacheErrors(t *testing.T) {
	store := newCountingStore()
	checker := &countingChecker{err: context.DeadlineExceeded}
	cached := NewCachedChecker(checker, relationcache.New(store, "", 0, relationcache.WithLocalCache(time.Minute, 16)))
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := cached.AreFriends(ctx, "usr_alice", "usr_bob"); err == nil {
			t.Fatal("expected the friends-rpc error to surface")
		}
	}
	if got := checker.callCount(); got != 2 {
		t.Fatalf("friends-rpc calls = %d, want 2 (errors must not be cached)", got)
	}
	if _, sets := store.counts(); sets != 0 {
		t.Fatalf("redis SETs = %d, want 0", sets)
	}
}
