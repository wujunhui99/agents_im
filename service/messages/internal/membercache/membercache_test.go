package membercache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/rediscache"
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

// --- L1 (process-local) coverage -------------------------------------------

// TestLocalCacheServesRepeatLookupsWithoutRedis: once the member set is warm, an
// L1 hit must not touch Redis at all (the whole point of the L1 layer).
func TestLocalCacheServesRepeatLookupsWithoutRedis(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 16))
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", []string{"usr_a", "usr_b"})
	getsBefore, _, _ := store.counts()

	for i := 0; i < 10; i++ {
		members, ok := cache.GetMembers(ctx, "grp_1")
		if !ok || len(members) != 2 {
			t.Fatalf("lookup %d: members = %v, ok = %v", i, members, ok)
		}
	}
	if gets, _, _ := store.counts(); gets != getsBefore {
		t.Fatalf("L1 hits issued %d Redis GETs, want 0", gets-getsBefore)
	}
}

// TestLocalCacheDisabledByDefault keeps the pre-L1 behavior: without an explicit
// WithLocalCache every lookup goes to Redis.
func TestLocalCacheDisabledByDefault(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0)
	if cache.local != nil {
		t.Fatal("L1 must be disabled unless WithLocalCache is passed")
	}
	ctx := context.Background()
	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})
	for i := 0; i < 3; i++ {
		if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
			t.Fatal("expected a Redis hit")
		}
	}
	if gets, _, _ := store.counts(); gets != 3 {
		t.Fatalf("Redis GETs = %d, want 3", gets)
	}
}

// TestLocalCacheTTLExpiryReturnsToRedis: after the L1 TTL the entry is gone and
// the next lookup re-reads Redis (which back-fills L1 again).
func TestLocalCacheTTLExpiryReturnsToRedis(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(20*time.Millisecond, 16))
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
		t.Fatal("expected an L1 hit")
	}
	if gets, _, _ := store.counts(); gets != 0 {
		t.Fatalf("warm L1 GETs = %d, want 0", gets)
	}

	time.Sleep(60 * time.Millisecond)
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
		t.Fatal("expected a Redis hit after the L1 TTL expired")
	}
	if gets, _, _ := store.counts(); gets != 1 {
		t.Fatalf("post-expiry Redis GETs = %d, want 1", gets)
	}
}

// TestLocalCacheCapacityEviction: with capacity 2 and three groups, the least
// recently used group is evicted and must fall back to Redis.
func TestLocalCacheCapacityEviction(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 2))
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})
	cache.SetMembers(ctx, "grp_2", []string{"usr_b"})
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok { // touch grp_1, so grp_2 is LRU
		t.Fatal("expected an L1 hit for grp_1")
	}
	cache.SetMembers(ctx, "grp_3", []string{"usr_c"}) // evicts grp_2

	getsBefore, _, _ := store.counts()
	if _, ok := cache.GetMembers(ctx, "grp_2"); !ok {
		t.Fatal("expected a Redis hit for the evicted group")
	}
	if gets, _, _ := store.counts(); gets != getsBefore+1 {
		t.Fatalf("evicted group GETs = %d, want %d", gets-getsBefore, 1)
	}
	// Back-filling grp_2 evicted the next LRU entry (grp_1), while grp_3 (just
	// written, never read) stays warm: both prove the LRU order, not just the size.
	if _, ok := cache.GetMembers(ctx, "grp_3"); !ok {
		t.Fatal("grp_3 must still be in L1")
	}
	if gets, _, _ := store.counts(); gets != getsBefore+1 {
		t.Fatalf("surviving L1 hit issued a Redis GET: delta = %d", gets-getsBefore)
	}
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
		t.Fatal("expected a Redis hit for grp_1 after it became the LRU entry")
	}
	if gets, _, _ := store.counts(); gets != getsBefore+2 {
		t.Fatalf("grp_1 GETs = %d, want %d", gets-getsBefore, 2)
	}
}

// TestLocalCacheDoesNotStoreEmptyOrBrokenAnswers: only a positive, decodable,
// non-empty member set may reach L1.
func TestLocalCacheDoesNotStoreEmptyOrBrokenAnswers(t *testing.T) {
	ctx := context.Background()

	emptyStore := newFakeStore()
	empty := New(emptyStore, "", 0, WithLocalCache(time.Minute, 16))
	empty.SetMembers(ctx, "grp_1", nil)
	if empty.local.Len() != 0 {
		t.Fatal("an empty member set must not be written to L1")
	}
	if _, ok := empty.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("an empty member set must not become an L1 hit")
	}

	errStore := newFakeStore()
	errStore.getErr = errors.New("redis: connection refused")
	withErr := New(errStore, "", 0, WithLocalCache(time.Minute, 16))
	if _, ok := withErr.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("a Redis error must be a miss")
	}
	if withErr.local.Len() != 0 {
		t.Fatal("a Redis error must not be cached in L1")
	}

	corruptStore := newFakeStore()
	corruptStore.values["agents_im:group_members:grp_1"] = "{not json"
	corrupt := New(corruptStore, "", 0, WithLocalCache(time.Minute, 16))
	if _, ok := corrupt.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("a corrupt payload must be a miss")
	}
	if corrupt.local.Len() != 0 {
		t.Fatal("a corrupt payload must not be cached in L1")
	}
}

func TestLocalCacheInvalidateDropsBothLayers(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(time.Minute, 16))
	ctx := context.Background()

	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})
	if _, ok := cache.GetMembers(ctx, "grp_1"); !ok {
		t.Fatal("expected an L1 hit")
	}
	cache.Invalidate(ctx, "grp_1")
	if cache.local.Len() != 0 {
		t.Fatal("Invalidate must drop the L1 entry")
	}
	if _, ok := cache.GetMembers(ctx, "grp_1"); ok {
		t.Fatal("expected a miss after invalidate")
	}
}

// TestLocalCacheConcurrentAccess is the -race guard for the L1 layer.
func TestLocalCacheConcurrentAccess(t *testing.T) {
	store := newFakeStore()
	cache := New(store, "", 0, WithLocalCache(2*time.Millisecond, 8))
	ctx := context.Background()
	cache.SetMembers(ctx, "grp_1", []string{"usr_a"})

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				groupID := "grp_" + string(rune('a'+(worker*3+i)%16))
				cache.SetMembers(ctx, groupID, []string{"usr_a", "usr_b"})
				// No hit assertion: another worker may invalidate the group
				// between Set and Get. Only the -race detector matters here.
				_, _ = cache.GetMembers(ctx, groupID)
				if i%7 == 0 {
					cache.Invalidate(ctx, groupID)
				}
			}
		}(worker)
	}
	wg.Wait()
}
