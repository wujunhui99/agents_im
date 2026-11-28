package membercache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/rediscache"
)

// fakeStore is a tiny in-memory rediscache.Store with failure injection.
type fakeStore struct {
	mu     sync.Mutex
	values map[string]string
	gets   int
	sets   int
	dels   int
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
	s.dels++
	for _, key := range keys {
		delete(s.values, key)
	}
	return nil
}

func (s *fakeStore) counts() (gets, sets, dels int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, s.sets, s.dels
}

func TestKeyFormatMatchesIssueContract(t *testing.T) {
	cache := New(newFakeStore(), "", 0)
	if got, want := cache.Key("grp_1"), "agents_im:group_members:grp_1"; got != want {
		t.Fatalf("key = %q, want %q", got, want)
	}
}

func TestTTLDefaultsAndClamps(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want time.Duration
	}{
		{0, DefaultTTL},
		{time.Second, MinTTL},
		{45 * time.Second, 45 * time.Second},
		{10 * time.Minute, MaxTTL},
	}
	for _, tc := range cases {
		if got := New(newFakeStore(), "", tc.in).TTL(); got != tc.want {
			t.Fatalf("ttl(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestNilCacheIsSafeAndAlwaysMisses(t *testing.T) {
	var cache *Cache
	if cache.Enabled() {
		t.Fatal("nil cache must report disabled")
	}
	if _, ok := cache.GetMembers(context.Background(), "grp_1"); ok {
		t.Fatal("nil cache must miss")
	}
	cache.SetMembers(context.Background(), "grp_1", []string{"usr_a"})
	cache.Invalidate(context.Background(), "grp_1")
}

func TestSetThenGetHits(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	ctx := context.Background()

	if _, ok := cache.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("cold cache must miss")
	}
	cache.SetMembers(ctx, "grp_1", []string{"usr_a", "usr_b"})

	members, ok := cache.GetMembers(ctx, "grp_1")
	if !ok {
		t.Fatal("warm cache must hit")
	}
	if len(members) != 2 || members[0] != "usr_a" || members[1] != "usr_b" {
		t.Fatalf("cached members = %v", members)
	}
	if _, _, _ = store.counts(); store.ttl != DefaultTTL {
		t.Fatalf("entry TTL = %s, want %s", store.ttl, DefaultTTL)
	}
}

func TestBackendErrorIsFailOpenMiss(t *testing.T) {
	store := newFakeStore()
	store.getErr = errors.New("redis: connection refused")
	cache := New(store, "", 0)

	if _, ok := cache.GetMembers(context.Background(), "grp_1"); ok {
		t.Fatal("a backend error must be a miss (fail-open), never a hit")
	}
}

func TestCorruptPayloadIsMiss(t *testing.T) {
	store := newFakeStore()
	store.values["agents_im:group_members:grp_1"] = "{not json"
	cache := New(store, "", 0)

	if _, ok := cache.GetMembers(context.Background(), "grp_1"); ok {
		t.Fatal("a corrupt payload must be a miss")
	}
}

// TestEmptyMemberSetIsNeverTrusted guards the catastrophic case: an empty cached
// set would reject every sender in the group.
func TestEmptyMemberSetIsNeverTrusted(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", nil) // must not even write
	if _, ok := cache.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("empty set must never be a hit")
	}

	// Even if someone writes an empty set externally, it is treated as a miss.
	store.values[cache.Key("grp_1")] = `{"members":[]}`
	if _, ok := cache.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("externally cached empty set must be a miss")
	}
}

func TestSetFailureDoesNotPanicOrBlock(t *testing.T) {
	store := newFakeStore()
	store.setErr = errors.New("redis: OOM")
	cache := New(store, "", 0)
	cache.SetMembers(context.Background(), "grp_1", []string{"usr_a"})
}

func TestInvalidateDropsEntry(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
		t.Fatal("expected a hit before invalidate")
	}
	cache.Invalidate(ctx, "grp_1")
	if _, ok := cache.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("expected a miss after invalidate")
	}
}
