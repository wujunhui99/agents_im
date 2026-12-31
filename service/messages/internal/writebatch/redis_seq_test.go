package writebatch

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSeqAllocator models the Redis INCRBY counter: one atomic counter per
// conversation, and a monotonic raise for the fallback reconciliation. It is
// deliberately independent of the fakeStore so a test can prove which allocator
// supplied a seq.
type fakeSeqAllocator struct {
	mu       sync.Mutex
	counters map[string]int64

	allocateErr error
	syncErr     error

	allocCalls int
	counts     []int
	syncs      []int64
}

func newFakeSeqAllocator() *fakeSeqAllocator {
	return &fakeSeqAllocator{counters: map[string]int64{}}
}

func (f *fakeSeqAllocator) Allocate(_ context.Context, conversationID string, count int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allocCalls++
	if f.allocateErr != nil {
		return 0, f.allocateErr
	}
	f.counts = append(f.counts, count)
	f.counters[conversationID] += int64(count)
	return f.counters[conversationID] - int64(count) + 1, nil
}

func (f *fakeSeqAllocator) SyncAtLeast(_ context.Context, conversationID string, seq int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.syncErr != nil {
		return f.syncErr
	}
	f.syncs = append(f.syncs, seq)
	if seq > f.counters[conversationID] {
		f.counters[conversationID] = seq
	}
	return nil
}

func (f *fakeSeqAllocator) counter(conversationID string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counters[conversationID]
}

func (f *fakeSeqAllocator) setAllocateErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allocateErr = err
}

func (f *fakeSeqAllocator) snapshotCounts() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.counts...)
}

func newRedisBatcher(t *testing.T, store *fakeStore, allocator SeqAllocator, fallback bool, cfg Config) *Batcher {
	t.Helper()
	cfg.SeqAllocator = allocator
	cfg.SeqAllocatorFallback = fallback
	return newTestBatcher(t, store, cfg)
}

// TestRedisSeqOneCounterPerBatch pins the batching contract: one INCRBY per
// batch (not per message) and the batch's seqs are consecutive.
func TestRedisSeqOneCounterPerBatch(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	first := make([]Item, 32)
	for i := range first {
		first[i] = testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i))
	}
	results, err := batcher.SubmitBatch(context.Background(), first)
	if err != nil {
		t.Fatalf("submit batch: %v", err)
	}
	for i, result := range results {
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("result %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}

	second := make([]Item, 5)
	for i := range second {
		second[i] = testItem("group:g1", "alice", fmt.Sprintf("cmid-b-%d", i), fmt.Sprintf("hash-b-%d", i))
	}
	results, err = batcher.SubmitBatch(context.Background(), second)
	if err != nil {
		t.Fatalf("submit second batch: %v", err)
	}
	for i, result := range results {
		if want := int64(33 + i); result.Row.Seq != want {
			t.Fatalf("second batch result %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}

	if got := allocator.snapshotCounts(); len(got) != 2 || got[0] != 32 || got[1] != 5 {
		t.Fatalf("INCRBY counts = %v, want [32 5] (one per batch, not per message)", got)
	}
	if got := allocator.counter("group:g1"); got != 37 {
		t.Fatalf("redis counter = %d, want 37", got)
	}
	if got := store.maxSeqFor("group:g1"); got != 37 {
		t.Fatalf("max_seq = %d, want 37", got)
	}
	// The Redis path must not touch the conversation-row allocator.
	if store.seqAllocCall != 0 || store.reserveCalls != 0 {
		t.Fatalf("postgres allocator was used: seqAllocCall=%d reserveCalls=%d", store.seqAllocCall, store.reserveCalls)
	}
}

// TestRedisSeqConcurrent500AreUnique is the multi-writer contract: 500
// concurrent sends of one conversation get 500 distinct seqs, even though they
// are folded into many batches.
func TestRedisSeqConcurrent500AreUnique(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	const total = 500
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seqs = make([]int64, 0, total)
		errs []error
	)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := batcher.Submit(context.Background(),
				testItem("group:hot", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			seqs = append(seqs, result.Row.Seq)
		}(i)
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("submit errors: %v", errs[:min(len(errs), 5)])
	}
	if len(seqs) != total {
		t.Fatalf("got %d seqs, want %d", len(seqs), total)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	for i, seq := range seqs {
		if want := int64(i + 1); seq != want {
			t.Fatalf("sorted seq[%d] = %d, want %d (duplicate or gap)", i, seq, want)
		}
	}
	if got := store.maxSeqFor("group:hot"); got != total {
		t.Fatalf("max_seq = %d, want %d", got, total)
	}
	if got := allocator.counter("group:hot"); got != total {
		t.Fatalf("redis counter = %d, want %d", got, total)
	}
}

// TestRedisSeqConcurrent100AcrossConversations also checks the per-conversation
// counters stay independent.
func TestRedisSeqConcurrent100AcrossConversations(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	const total = 100
	conversations := []string{"group:a", "group:b", "group:c", "group:d"}
	var wg sync.WaitGroup
	errCh := make(chan error, total)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			conversation := conversations[i%len(conversations)]
			if _, err := batcher.Submit(context.Background(),
				testItem(conversation, "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i))); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("submit: %v", err)
	}
	for _, conversation := range conversations {
		if got := allocator.counter(conversation); got != 25 {
			t.Fatalf("%s counter = %d, want 25", conversation, got)
		}
		if got := store.maxSeqFor(conversation); got != 25 {
			t.Fatalf("%s max_seq = %d, want 25", conversation, got)
		}
	}
}

// TestRedisSeqIdempotentReplayDoesNotAllocate is the #704 requirement: a replay
// of the same (sender, client_msg_id) must not consume a new seq.
func TestRedisSeqIdempotentReplayDoesNotAllocate(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	item := testItem("single:alice:bob", "alice", "cmid-replay", "hash-1")
	first, err := batcher.Submit(context.Background(), item)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if first.Row.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", first.Row.Seq)
	}
	replay, err := batcher.Submit(context.Background(), item)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Deduplicated || replay.Row.Seq != 1 {
		t.Fatalf("replay = dedup %v seq %d, want dedup true seq 1", replay.Deduplicated, replay.Row.Seq)
	}
	if got := allocator.counter("single:alice:bob"); got != 1 {
		t.Fatalf("redis counter = %d, want 1 (replay must not consume a seq)", got)
	}
	if allocCalls := allocator.allocCalls; allocCalls != 1 {
		t.Fatalf("INCRBY calls = %d, want 1", allocCalls)
	}
	if store.maxSeqFor("single:alice:bob") != 1 {
		t.Fatalf("max_seq = %d, want 1", store.maxSeqFor("single:alice:bob"))
	}
}

// TestRedisSeqFailClosed: the default OnRedisError=fail refuses the send and
// writes nothing.
func TestRedisSeqFailClosed(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	allocator.setAllocateErr(errors.New("connection refused"))
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	_, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-1", "hash-1"))
	if err == nil {
		t.Fatal("submit must fail when Redis allocation fails and fallback is off")
	}
	if !strings.Contains(err.Error(), "seq allocator") {
		t.Fatalf("error = %v, want a seq allocator error", err)
	}
	if store.countRows() != 0 || store.maxSeqFor("group:g1") != 0 {
		t.Fatalf("fail-closed left rows=%d max_seq=%d, want 0/0", store.countRows(), store.maxSeqFor("group:g1"))
	}
}

// TestRedisSeqFallbackPostgres: with fallback enabled a Redis failure still
// commits the message from the conversation row, and the Redis counter is
// raised to the Postgres watermark so recovery cannot reuse the seq.
func TestRedisSeqFallbackPostgres(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, true, Config{Window: time.Millisecond, MaxBatch: 32})

	allocator.setAllocateErr(errors.New("redis timeout"))
	first, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-1", "hash-1"))
	if err != nil {
		t.Fatalf("fallback submit: %v", err)
	}
	if first.Row.Seq != 1 {
		t.Fatalf("fallback seq = %d, want 1", first.Row.Seq)
	}
	if store.seqAllocCall != 1 {
		t.Fatalf("postgres allocator calls = %d, want 1", store.seqAllocCall)
	}
	// The counter must not stay behind the Postgres watermark.
	if got := allocator.counter("group:g1"); got != 1 {
		t.Fatalf("redis counter after fallback = %d, want 1 (reconciled)", got)
	}

	// Redis recovers: the next range must start ABOVE the fallback seq.
	allocator.setAllocateErr(nil)
	second, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-2", "hash-2"))
	if err != nil {
		t.Fatalf("submit after recovery: %v", err)
	}
	if second.Row.Seq != 2 {
		t.Fatalf("seq after recovery = %d, want 2 (no collision with the fallback seq)", second.Row.Seq)
	}
	if got := store.maxSeqFor("group:g1"); got != 2 {
		t.Fatalf("max_seq = %d, want 2", got)
	}
}

// TestRedisSeqFallbackRequiresSyncer: an allocator that cannot be reconciled
// must not be used as a fallback, because a later allocation could duplicate a
// seq that Postgres already wrote.
func TestRedisSeqFallbackRequiresSyncer(t *testing.T) {
	store := newFakeStore()
	// failingAllocateOnly has Allocate but not SyncAtLeast.
	batcher := newRedisBatcher(t, store, &failingAllocateOnly{}, true, Config{Window: time.Millisecond, MaxBatch: 32})
	if _, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-1", "hash-1")); err == nil {
		t.Fatal("fallback without SyncAtLeast must be refused")
	}
	if store.countRows() != 0 {
		t.Fatalf("refused fallback wrote %d rows", store.countRows())
	}
}

type failingAllocateOnly struct{}

func (f *failingAllocateOnly) Allocate(context.Context, string, int) (int64, error) {
	return 0, errors.New("redis unavailable")
}

// TestRedisSeqPostgresInsertFailureLeavesHole pins the documented hole
// semantics: the INCRBY is not rolled back, so the failed batch's seqs are
// skipped by the next successful one, and max_seq still equals the greatest
// WRITTEN seq.
func TestRedisSeqPostgresInsertFailureLeavesHole(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	first, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-1", "hash-1"))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if first.Row.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", first.Row.Seq)
	}

	store.failInsertCall = store.insertCalls + 1
	store.failInsertErr = errors.New("insert failed")
	if _, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-2", "hash-2")); err == nil {
		t.Fatal("second submit must fail (simulated INSERT failure)")
	}
	// Seq 2 was allocated and is now a hole.
	if got := allocator.counter("group:g1"); got != 2 {
		t.Fatalf("redis counter = %d, want 2 (seq 2 consumed, not rolled back)", got)
	}
	if got := store.maxSeqFor("group:g1"); got != 1 {
		t.Fatalf("max_seq = %d, want 1 (failed batch must not advance the watermark)", got)
	}

	store.failInsertCall = 0
	third, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-3", "hash-3"))
	if err != nil {
		t.Fatalf("third submit: %v", err)
	}
	if third.Row.Seq != 3 {
		t.Fatalf("third seq = %d, want 3 (seq 2 is a hole)", third.Row.Seq)
	}
	if got := store.maxSeqFor("group:g1"); got != 3 {
		t.Fatalf("max_seq = %d, want 3", got)
	}
	// The committed rows are exactly {1, 3}; a reader bounded by max_seq sees
	// both and nothing else.
	store.mu.Lock()
	var written []int64
	for _, row := range store.rows {
		written = append(written, row.Seq)
	}
	maxSeq := store.maxSeq["group:g1"]
	store.mu.Unlock()
	sort.Slice(written, func(i, j int) bool { return written[i] < written[j] })
	if len(written) != 2 || written[0] != 1 || written[1] != 3 {
		t.Fatalf("written seqs = %v, want [1 3]", written)
	}
	if maxSeq != 3 {
		t.Fatalf("max_seq = %d, want 3", maxSeq)
	}
}

// TestRedisSeqMaxSeqTracksWrittenRows proves the read model stays consistent:
// after every batch max_seq is the greatest committed seq, and every committed
// row is inside [1, max_seq] — the pull/unread boundary therefore never hides a
// message (holes are skipped, not silenced).
func TestRedisSeqMaxSeqTracksWrittenRows(t *testing.T) {
	store := newFakeStore()
	allocator := newFakeSeqAllocator()
	batcher := newRedisBatcher(t, store, allocator, false, Config{Window: time.Millisecond, MaxBatch: 32})

	// One batch fails mid-way, then three succeed: holes are in the middle.
	store.failInsertCall = 1
	store.failInsertErr = errors.New("insert failed")
	if _, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-fail", "hash-fail")); err == nil {
		t.Fatal("first submit must fail")
	}
	store.failInsertCall = 0

	for i := 0; i < 3; i++ {
		items := make([]Item, 10)
		for j := range items {
			items[j] = testItem("group:g1", "alice", fmt.Sprintf("cmid-%d-%d", i, j), fmt.Sprintf("hash-%d-%d", i, j))
		}
		if _, err := batcher.SubmitBatch(context.Background(), items); err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
	}

	store.mu.Lock()
	maxSeq := store.maxSeq["group:g1"]
	written := make([]int64, 0, len(store.rows))
	for _, row := range store.rows {
		written = append(written, row.Seq)
	}
	store.mu.Unlock()

	if len(written) != 30 {
		t.Fatalf("committed rows = %d, want 30", len(written))
	}
	var greatest int64
	for _, seq := range written {
		if seq > greatest {
			greatest = seq
		}
		if seq > maxSeq {
			t.Fatalf("committed seq %d is above max_seq %d: a pull bounded by max_seq would miss it", seq, maxSeq)
		}
	}
	if maxSeq != greatest {
		t.Fatalf("max_seq = %d, want greatest written seq %d", maxSeq, greatest)
	}
	// The failed batch consumed 1 seq (hole 1): successful seqs start at 2.
	if got := allocator.counter("group:g1"); got != maxSeq {
		t.Fatalf("redis counter = %d, want max_seq %d (no failures after the first)", got, maxSeq)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
