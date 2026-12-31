package publicmap

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// recordingDirectory is a Directory double that records every call and the exact
// id list it received, so a test can prove a cache hit did not reach the
// directory and that duplicate ids were queried once.
type recordingDirectory struct {
	mu       sync.Mutex
	accounts map[string]string
	groups   map[string]string
	messages map[string]string

	accountCalls int
	groupCalls   int
	messageCalls int

	accountIDs []string
	groupIDs   []string
	messageIDs []string

	err error
	// gate, when non-nil, blocks every directory call until it is closed. It lets
	// a concurrency test hold the first miss in flight while other callers arrive.
	gate <-chan struct{}
}

func (d *recordingDirectory) AccountPublicIDs(ctx context.Context, ids []string) (map[string]string, error) {
	d.mu.Lock()
	d.accountCalls++
	d.accountIDs = append([]string(nil), ids...)
	err, gate := d.err, d.gate
	d.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	return lookupIn(d.accounts, ids), nil
}

func (d *recordingDirectory) GroupPublicIDs(ctx context.Context, ids []string) (map[string]string, error) {
	d.mu.Lock()
	d.groupCalls++
	d.groupIDs = append([]string(nil), ids...)
	err := d.err
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return lookupIn(d.groups, ids), nil
}

func (d *recordingDirectory) MessagePublicIDs(ctx context.Context, ids []string) (map[string]string, error) {
	d.mu.Lock()
	d.messageCalls++
	d.messageIDs = append([]string(nil), ids...)
	err := d.err
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return lookupIn(d.messages, ids), nil
}

func (d *recordingDirectory) counts() (accounts, groups, messages int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.accountCalls, d.groupCalls, d.messageCalls
}

func (d *recordingDirectory) lastAccountIDs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.accountIDs...)
}

func lookupIn(mapping map[string]string, ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if value, ok := mapping[id]; ok {
			out[id] = value
		}
	}
	return out
}

// fakeClock is a deterministic time source shared by the cache's TTL and LRU.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1700000000, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func testCacheConfig() CacheConfig {
	return CacheConfig{
		Enabled:         true,
		TTL:             time.Minute,
		NegativeTTL:     5 * time.Second,
		AccountCapacity: 16,
		GroupCapacity:   16,
		MessageCapacity: 16,
	}
}

// newTestEnricher builds an Enricher over the recording directory with an
// injectable clock, returning both the enricher and the cache decorator so a
// test can inspect LRU size/evictions.
func newTestEnricher(dir Directory, cfg CacheConfig, clock *fakeClock) (*Enricher, *cachedDirectory) {
	cache := newCachedDirectory(dir, cfg, clock.Now)
	return &Enricher{dir: cache}, cache
}

func singleMessage(sender, receiver, group, trigger string) *domainmodel.Message {
	return &domainmodel.Message{
		SenderID:   sender,
		ReceiverID: receiver,
		GroupID:    group,
		Agent:      domainmodel.AgentMetadata{TriggerMessageID: trigger},
	}
}

func TestCacheHitDoesNotQueryDirectory(t *testing.T) {
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A"}}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), newFakeClock())
	message := singleMessage("111", "", "", "")

	enricher.Enrich(context.Background(), message)
	enricher.Enrich(context.Background(), message)

	if accounts, groups, messages := dir.counts(); accounts != 1 || groups != 0 || messages != 0 {
		t.Fatalf("directory calls = accounts:%d groups:%d messages:%d, want 1/0/0 (second enrich must hit the cache)",
			accounts, groups, messages)
	}
	if message.SenderPublicID != "hum_A" {
		t.Fatalf("sender public = %q, want hum_A", message.SenderPublicID)
	}
}

func TestCacheExpiryRequerries(t *testing.T) {
	clock := newFakeClock()
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A"}}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), clock)
	message := singleMessage("111", "", "", "")

	enricher.Enrich(context.Background(), message)
	clock.Advance(61 * time.Second) // past the 1min TTL
	enricher.Enrich(context.Background(), message)

	if accounts, _, _ := dir.counts(); accounts != 2 {
		t.Fatalf("account directory calls = %d, want 2 after the positive entry expired", accounts)
	}
}

func TestNegativeCacheAvoidsRepeatedLookups(t *testing.T) {
	clock := newFakeClock()
	dir := &recordingDirectory{accounts: map[string]string{}}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), clock)
	message := singleMessage("999", "", "", "")

	enricher.Enrich(context.Background(), message)
	enricher.Enrich(context.Background(), message)
	if accounts, _, _ := dir.counts(); accounts != 1 {
		t.Fatalf("account directory calls = %d, want 1 (negative entry must be served from cache)", accounts)
	}
	if message.SenderPublicID != "" {
		t.Fatalf("unknown sender must stay empty, got %q", message.SenderPublicID)
	}

	// The negative entry is much shorter lived than a positive one.
	clock.Advance(6 * time.Second) // > NegativeTTL(5s), < TTL(1min)
	enricher.Enrich(context.Background(), message)
	if accounts, _, _ := dir.counts(); accounts != 2 {
		t.Fatalf("account directory calls = %d, want 2 after the negative entry expired", accounts)
	}
}

// TestNegativeExpiryDoesNotDropPositiveEntry pins the per-entry TTL: an id found
// absent expiring must not invalidate a mapping that was found.
func TestNegativeExpiryDoesNotDropPositiveEntry(t *testing.T) {
	clock := newFakeClock()
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A"}}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), clock)

	enricher.Enrich(context.Background(), singleMessage("111", "999", "", ""))
	clock.Advance(6 * time.Second) // negative for 999 gone, positive for 111 alive
	enricher.Enrich(context.Background(), singleMessage("111", "999", "", ""))

	if accounts, _, _ := dir.counts(); accounts != 2 {
		// Second call still needs one query for 999 only; 111 must not re-query.
		t.Fatalf("account directory calls = %d, want 2", accounts)
	}
	if got := dir.lastAccountIDs(); len(got) != 1 || got[0] != "999" {
		t.Fatalf("re-queried ids = %v, want only the expired negative [999]", got)
	}
}

func TestEmptyIDListsSkipDirectory(t *testing.T) {
	dir := &recordingDirectory{}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), newFakeClock())

	// No ids at all: a nil-ish message must not trigger any of the three queries.
	enricher.Enrich(context.Background(), &domainmodel.Message{})
	if accounts, groups, messages := dir.counts(); accounts != 0 || groups != 0 || messages != 0 {
		t.Fatalf("directory calls = %d/%d/%d, want 0/0/0 for a message with no refs", accounts, groups, messages)
	}

	// Single chat: accounts are looked up, group/trigger buckets are empty and are
	// not queried at all.
	dir2 := &recordingDirectory{accounts: map[string]string{"111": "hum_A", "222": "hum_B"}}
	enricher2, _ := newTestEnricher(dir2, testCacheConfig(), newFakeClock())
	enricher2.Enrich(context.Background(), singleMessage("111", "222", "", ""))
	if accounts, groups, messages := dir2.counts(); accounts != 1 || groups != 0 || messages != 0 {
		t.Fatalf("directory calls = %d/%d/%d, want 1/0/0 (empty group/trigger must skip the query)", accounts, groups, messages)
	}
}

func TestDuplicateIDsAreQueriedOnce(t *testing.T) {
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A", "222": "hum_B"}}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), newFakeClock())

	enricher.Enrich(context.Background(),
		singleMessage("111", "222", "", ""),
		singleMessage("111", "222", "", ""),
		singleMessage("222", "111", "", ""),
	)

	if accounts, _, _ := dir.counts(); accounts != 1 {
		t.Fatalf("account directory calls = %d, want 1 for one de-duplicated batch", accounts)
	}
	ids := dir.lastAccountIDs()
	if len(ids) != 2 {
		t.Fatalf("queried account ids = %v, want 2 unique ids", ids)
	}
	seen := map[string]bool{ids[0]: true, ids[1]: true}
	if !seen["111"] || !seen["222"] {
		t.Fatalf("queried account ids = %v, want 111 and 222", ids)
	}
}

func TestCapacityEvictionKeepsBound(t *testing.T) {
	clock := newFakeClock()
	dir := &recordingDirectory{accounts: map[string]string{
		"a": "hum_A", "b": "hum_B", "c": "hum_C",
	}}
	cfg := testCacheConfig()
	cfg.AccountCapacity = 2
	enricher, cache := newTestEnricher(dir, cfg, clock)

	for _, id := range []string{"a", "b", "c"} {
		enricher.Enrich(context.Background(), singleMessage(id, "", "", ""))
	}
	if got := cache.accounts.Len(); got != 2 {
		t.Fatalf("account cache Len() = %d, want the bound 2", got)
	}
	if got := cache.accounts.Evictions(); got != 1 {
		t.Fatalf("account cache Evictions() = %d, want 1", got)
	}
	// "a" was the least recently used and must be gone: a new enrich re-queries it.
	before, _, _ := dir.counts()
	enricher.Enrich(context.Background(), singleMessage("a", "", "", ""))
	after, _, _ := dir.counts()
	if after != before+1 {
		t.Fatalf("evicted id was served from cache (account calls %d -> %d)", before, after)
	}
}

// TestConcurrentMissesCollapse covers both -race safety and the singleflight
// contract: many goroutines ask for the same cold id while the directory call is
// deliberately held open, and exactly one query runs.
func TestConcurrentMissesCollapse(t *testing.T) {
	gate := make(chan struct{})
	dir := &recordingDirectory{
		accounts: map[string]string{"111": "hum_A", "222": "hum_B"},
		gate:     gate,
	}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), newFakeClock())

	const workers = 64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			message := singleMessage("111", "222", "", "")
			enricher.Enrich(context.Background(), message)
			if message.SenderPublicID != "hum_A" || message.ReceiverPublicID != "hum_B" {
				t.Errorf("worker %d: sender/receiver public = %q/%q", i, message.SenderPublicID, message.ReceiverPublicID)
			}
		}(i)
	}
	close(start)
	// Give the goroutines time to join the in-flight singleflight call, then
	// release the directory. Late arrivals are served by the now-warm cache.
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()

	if accounts, _, _ := dir.counts(); accounts != 1 {
		t.Fatalf("account directory calls = %d, want 1 (concurrent identical misses must collapse)", accounts)
	}
}

func TestDisabledCachePassesThrough(t *testing.T) {
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A"}}
	cfg := testCacheConfig()
	cfg.Enabled = false
	enricher := NewCached(dir, cfg)

	enricher.Enrich(context.Background(), singleMessage("111", "", "", ""))
	enricher.Enrich(context.Background(), singleMessage("111", "", "", ""))

	if accounts, _, _ := dir.counts(); accounts != 2 {
		t.Fatalf("account directory calls = %d, want 2 with the cache disabled", accounts)
	}
	// The disabled path must not even build the decorator.
	if _, ok := enricher.dir.(*cachedDirectory); ok {
		t.Fatal("disabled cache must wrap the plain directory, not the cache decorator")
	}
}

func TestDirectoryErrorIsNotCached(t *testing.T) {
	dir := &recordingDirectory{err: errors.New("pg down")}
	enricher, _ := newTestEnricher(dir, testCacheConfig(), newFakeClock())
	message := singleMessage("111", "", "", "")

	enricher.Enrich(context.Background(), message)
	enricher.Enrich(context.Background(), message)

	if accounts, _, _ := dir.counts(); accounts != 2 {
		t.Fatalf("account directory calls = %d, want 2 (errors must never be cached)", accounts)
	}
	if message.SenderPublicID != "" {
		t.Fatalf("failed enrichment must leave the public id empty, got %q", message.SenderPublicID)
	}
}

func TestCachedDirectoryReturnsOnlyResolvedIDs(t *testing.T) {
	clock := newFakeClock()
	dir := &recordingDirectory{accounts: map[string]string{"111": "hum_A"}}
	cache := newCachedDirectory(dir, testCacheConfig(), clock.Now)

	got, err := cache.AccountPublicIDs(context.Background(), []string{"111", "999", "  "})
	if err != nil {
		t.Fatalf("AccountPublicIDs: %v", err)
	}
	if len(got) != 1 || got["111"] != "hum_A" {
		t.Fatalf("resolved map = %v, want only 111 -> hum_A (unknown ids stay absent)", got)
	}
	got, err = cache.AccountPublicIDs(context.Background(), []string{"111", "999"})
	if err != nil {
		t.Fatalf("AccountPublicIDs (warm): %v", err)
	}
	if len(got) != 1 || got["111"] != "hum_A" {
		t.Fatalf("warm resolved map = %v, want only 111 -> hum_A", got)
	}
	if accounts, _, _ := dir.counts(); accounts != 1 {
		t.Fatalf("account directory calls = %d, want 1 (negative entries satisfy the second call)", accounts)
	}
}

func TestCacheConfigDefaultsAndClamps(t *testing.T) {
	got := CacheConfig{Enabled: true}.normalized()
	if got.TTL != DefaultCacheTTL || got.NegativeTTL != DefaultNegativeTTL {
		t.Fatalf("defaults = %s/%s, want %s/%s", got.TTL, got.NegativeTTL, DefaultCacheTTL, DefaultNegativeTTL)
	}
	if got.AccountCapacity != DefaultAccountCapacity ||
		got.GroupCapacity != DefaultGroupCapacity || got.MessageCapacity != DefaultMessageCapacity {
		t.Fatalf("default capacities = %d/%d/%d", got.AccountCapacity, got.GroupCapacity, got.MessageCapacity)
	}

	got = CacheConfig{TTL: 10 * time.Millisecond, NegativeTTL: time.Hour}.normalized()
	if got.TTL != MinCacheTTL {
		t.Fatalf("TTL clamp = %s, want %s", got.TTL, MinCacheTTL)
	}
	if got.NegativeTTL != got.TTL {
		t.Fatalf("NegativeTTL = %s, want it capped at TTL %s", got.NegativeTTL, got.TTL)
	}

	got = CacheConfig{TTL: 100 * 24 * time.Hour}.normalized()
	if got.TTL != MaxCacheTTL {
		t.Fatalf("TTL clamp = %s, want %s", got.TTL, MaxCacheTTL)
	}
}
