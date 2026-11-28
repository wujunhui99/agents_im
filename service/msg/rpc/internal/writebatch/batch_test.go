package writebatch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/zeromicro/go-zero/core/stores/sqlx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
)

// ---- in-memory data layer -------------------------------------------------
//
// fakeStore emulates the two properties the batcher depends on:
//   - the conversation row lock serialises seq allocation (here: one mutex);
//   - a failed transaction leaves no row and gives the seq range back (here:
//     rows inserted inside the transaction are deleted and max_seq restored).
//
// Externally committed rows (the "concurrent duplicate" in the idempotency-race
// test) are injected through seedExternal and survive the rollback, exactly like
// a row committed by a different connection.

type fakeStore struct {
	mu           sync.Mutex
	rows         map[string]*model.Messages
	maxSeq       map[string]int64
	insertCalls  int
	insertedRows int
	seqAllocCall int
	findCalls    int
	maxBatch     int

	inTx       bool
	txInserted []string
	txSeqRange map[string]int64

	// insertStarted is closed when the first insert begins (test sync point).
	insertStarted chan struct{}
	startOnce     sync.Once
	// blockInsert makes the first insert wait for releaseInsert.
	blockInsert   bool
	releaseInsert chan struct{}
	// failInsertCall makes the Nth insert return failInsertErr.
	failInsertCall int
	failInsertErr  error
	// gates[n] blocks the Nth insert until the channel is closed (per-call gates,
	// so a test can hold one batch while a later batch runs).
	gates map[int]chan struct{}
	// seedAfterFind injects externally committed rows right after the first
	// idempotency SELECT (simulates a duplicate that commits between our SELECT
	// and our INSERT, after taking its own seq).
	seedAfterFind []*model.Messages
	seedOnce      sync.Once
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		rows:   map[string]*model.Messages{},
		maxSeq: map[string]int64{},
	}
}

func fakeRowKey(senderID, clientMsgID string) string { return senderID + "\x00" + clientMsgID }

func (s *fakeStore) beginTx() {
	s.inTx = true
	s.txInserted = nil
	s.txSeqRange = map[string]int64{}
}

func (s *fakeStore) endTx() {
	s.inTx = false
	s.txInserted = nil
	s.txSeqRange = nil
}

func (s *fakeStore) copyMaxSeq() map[string]int64 {
	copied := make(map[string]int64, len(s.maxSeq))
	for key, value := range s.maxSeq {
		copied[key] = value
	}
	return copied
}

// seedExternal records a row committed by another transaction.
func (s *fakeStore) seedExternal(row *model.Messages) {
	copied := *row
	s.rows[fakeRowKey(row.SenderAccountId, row.ClientMsgId)] = &copied
	if row.Seq > s.maxSeq[row.ConversationId] {
		s.maxSeq[row.ConversationId] = row.Seq
	}
}

func (s *fakeStore) countRows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rows)
}

func (s *fakeStore) maxSeqFor(conversationID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxSeq[conversationID]
}

type fakeMessages struct {
	model.MessagesModel
	store *fakeStore
}

func (f *fakeMessages) WithSession(sqlx.Session) model.MessagesModel { return f }

func (f *fakeMessages) Transact(ctx context.Context, fn func(context.Context, sqlx.Session) error) error {
	f.store.mu.Lock()
	insertedRows := f.store.insertedRows
	f.store.beginTx()
	f.store.mu.Unlock()

	err := fn(ctx, nil)

	f.store.mu.Lock()
	if err != nil {
		for _, key := range f.store.txInserted {
			delete(f.store.rows, key)
		}
		f.store.insertedRows = insertedRows
		// Give back only this transaction's reservation; a row committed by
		// another transaction (seedExternal) keeps its seq.
		for conversationID, reserved := range f.store.txSeqRange {
			f.store.maxSeq[conversationID] -= reserved
		}
	}
	f.store.endTx()
	f.store.mu.Unlock()
	return err
}

func (f *fakeMessages) FindByIdempotencyKeys(_ context.Context, keys []model.IdempotencyKey) (map[model.IdempotencyKey]*model.Messages, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.findCalls++
	found := make(map[model.IdempotencyKey]*model.Messages, len(keys))
	for _, key := range keys {
		row, ok := f.store.rows[fakeRowKey(key.SenderID, key.ClientMsgID)]
		if !ok {
			continue
		}
		copied := *row
		found[key] = &copied
	}
	f.store.seedOnce.Do(func() {
		for _, row := range f.store.seedAfterFind {
			f.store.seedExternal(row)
		}
	})
	return found, nil
}

func (f *fakeMessages) InsertBatchReturning(_ context.Context, rows []*model.Messages) ([]*model.Messages, error) {
	f.store.mu.Lock()
	f.store.insertCalls++
	call := f.store.insertCalls
	if len(rows) > f.store.maxBatch {
		f.store.maxBatch = len(rows)
	}
	block := f.store.blockInsert
	release := f.store.releaseInsert
	started := f.store.insertStarted
	gate := f.store.gates[call]
	if block {
		f.store.blockInsert = false
	}
	f.store.mu.Unlock()

	if started != nil {
		f.store.startOnce.Do(func() { close(started) })
	}
	if block && release != nil {
		<-release
	}
	if gate != nil {
		<-gate
	}
	if f.store.failInsertCall == call && f.store.failInsertErr != nil {
		return nil, f.store.failInsertErr
	}

	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		key := fakeRowKey(row.SenderAccountId, row.ClientMsgId)
		if _, exists := f.store.rows[key]; exists {
			return nil, &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"}
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"}
		}
		seen[key] = struct{}{}
	}

	inserted := make([]*model.Messages, 0, len(rows))
	for _, row := range rows {
		copied := *row
		if copied.ServerReceivedAt.IsZero() {
			copied.ServerReceivedAt = time.Now().UTC()
		}
		key := fakeRowKey(copied.SenderAccountId, copied.ClientMsgId)
		stored := copied
		f.store.rows[key] = &stored
		f.store.txInserted = append(f.store.txInserted, key)
		f.store.insertedRows++
		inserted = append(inserted, &stored)
	}
	return inserted, nil
}

type fakeThreads struct {
	model.ConversationThreadsModel
	store *fakeStore
}

func (f *fakeThreads) WithSession(sqlx.Session) model.ConversationThreadsModel { return f }

func (f *fakeThreads) AllocateSeqRange(_ context.Context, conversationID string, _ model.UpsertConversationParams, count int) (int64, error) {
	if count <= 0 {
		return 0, errors.New("count must be positive")
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.seqAllocCall++
	f.store.maxSeq[conversationID] += int64(count)
	f.store.txSeqRange[conversationID] += int64(count)
	return f.store.maxSeq[conversationID], nil
}

// ---- helpers --------------------------------------------------------------

var testMessageID int64 = 1000

func nextTestMessageID() int64 { return atomic.AddInt64(&testMessageID, 1) }

func testItem(conversationID, senderID, clientMsgID, payloadHash string) Item {
	return Item{
		Row: &model.Messages{
			MessageId:        nextTestMessageID(),
			ClientMsgId:      clientMsgID,
			SenderAccountId:  senderID,
			ConversationId:   conversationID,
			ConversationType: 1,
			ContentType:      1,
			Content:          `{"text":"hello"}`,
			PayloadHash:      payloadHash,
			ClientSendTime:   sql.NullTime{Time: time.Now().UTC(), Valid: true},
		},
		Conversation: model.UpsertConversationParams{
			ChatType:    model.ChatTypeSingle,
			SingleUserA: senderID,
			SingleUserB: "usr_bob",
		},
	}
}

func newTestBatcher(t *testing.T, store *fakeStore, cfg Config) *Batcher {
	t.Helper()
	batcher, err := New(&fakeMessages{store: store}, &fakeThreads{store: store}, cfg)
	if err != nil {
		t.Fatalf("new batcher: %v", err)
	}
	return batcher
}

// waitForPending eventually observes want requests queued for the conversation.
func waitForPending(t *testing.T, batcher *Batcher, conversationID string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		batcher.mu.Lock()
		queued := 0
		if conversation := batcher.convs[conversationID]; conversation != nil {
			queued = len(conversation.pending)
		}
		batcher.mu.Unlock()
		if queued >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d queued requests", want)
}

// ---- tests ----------------------------------------------------------------

// TestSubmitSingleMessageTakesFastPath: with no other request queued the batch
// must not wait for the growth window (contract: no added latency without
// concurrency). The window is set to 50ms so a wait would be obvious.
func TestSubmitSingleMessageTakesFastPath(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{Window: 50 * time.Millisecond})

	start := time.Now()
	result, err := batcher.Submit(context.Background(), testItem("single:alice:bob", "alice", "cmid-1", "hash-1"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if elapsed >= 25*time.Millisecond {
		t.Fatalf("single submit waited %s; the idle fast path must not wait for the window", elapsed)
	}
	if result.Deduplicated {
		t.Fatal("first send must not be deduplicated")
	}
	if result.Row.Seq != 1 {
		t.Fatalf("seq = %d, want 1", result.Row.Seq)
	}
	if store.insertCalls != 1 || store.insertedRows != 1 || store.maxSeqFor("single:alice:bob") != 1 {
		t.Fatalf("insertCalls=%d insertedRows=%d maxSeq=%d, want 1/1/1",
			store.insertCalls, store.insertedRows, store.maxSeqFor("single:alice:bob"))
	}
}

// TestConcurrentSubmitsShareOneTransaction: requests queued while a batch is in
// flight become ONE follow-up transaction with one multi-row insert.
func TestConcurrentSubmitsShareOneTransaction(t *testing.T) {
	store := newFakeStore()
	store.insertStarted = make(chan struct{})
	store.blockInsert = true
	store.releaseInsert = make(chan struct{})
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 32})

	const followers = 7
	results := make([]Result, followers+1)
	errs := make([]error, followers+1)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0], errs[0] = batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-0", "hash-0"))
	}()
	select {
	case <-store.insertStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first insert never started")
	}

	for i := 1; i <= followers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = batcher.Submit(context.Background(), testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
		}(i)
	}
	waitForPending(t, batcher, "group:g1", followers)
	close(store.releaseInsert)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
	}
	seen := map[int64]string{}
	for i, result := range results {
		seq := result.Row.Seq
		if seq <= 0 {
			t.Fatalf("submit %d got seq %d", i, seq)
		}
		if other, duplicate := seen[seq]; duplicate {
			t.Fatalf("duplicate seq %d (requests %s and %d)", seq, other, i)
		}
		seen[seq] = fmt.Sprintf("%d", i)
	}
	for seq := int64(1); seq <= followers+1; seq++ {
		if _, ok := seen[seq]; !ok {
			t.Fatalf("missing seq %d", seq)
		}
	}
	if store.insertCalls != 2 {
		t.Fatalf("insert calls = %d, want 2 (leader batch + one grouped follower batch)", store.insertCalls)
	}
	if store.maxBatch != followers {
		t.Fatalf("largest insert batch = %d, want %d (one multi-row INSERT)", store.maxBatch, followers)
	}
	if got := store.maxSeqFor("group:g1"); got != followers+1 {
		t.Fatalf("max_seq = %d, want %d", got, followers+1)
	}
}

// TestBatchSizeIsCapped: a burst larger than MaxBatch is split into full batches.
func TestBatchSizeIsCapped(t *testing.T) {
	store := newFakeStore()
	store.insertStarted = make(chan struct{})
	store.blockInsert = true
	store.releaseInsert = make(chan struct{})
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 8})

	const total = 20
	var wg sync.WaitGroup
	errs := make([]error, total)
	seqs := make([]int64, total)

	wg.Add(1)
	go func() {
		defer wg.Done()
		result, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-0", "hash-0"))
		errs[0] = err
		if err == nil {
			seqs[0] = result.Row.Seq
		}
	}()
	select {
	case <-store.insertStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first insert never started")
	}
	for i := 1; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
			errs[i] = err
			if err == nil {
				seqs[i] = result.Row.Seq
			}
		}(i)
	}
	waitForPending(t, batcher, "group:g1", total-1)
	close(store.releaseInsert)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
	}
	if store.maxBatch > 8 {
		t.Fatalf("largest batch = %d, must not exceed MaxBatch 8", store.maxBatch)
	}
	// 1 leader row, then 19 followers in batches of at most 8: 8 + 8 + 3.
	if store.insertCalls != 4 {
		t.Fatalf("insert calls = %d, want 4 (1 + 8 + 8 + 3)", store.insertCalls)
	}
	unique := map[int64]struct{}{}
	for _, seq := range seqs {
		unique[seq] = struct{}{}
	}
	if len(unique) != total || store.maxSeqFor("group:g1") != total {
		t.Fatalf("seqs=%v max_seq=%d, want %d unique seqs", seqs, store.maxSeqFor("group:g1"), total)
	}
}

// TestFailedBatchRollsBackWholeGroup: when one batch's insert fails, none of that
// batch's rows exist and the reserved seq range is given back; other committed
// batches keep their seqs.
func TestFailedBatchRollsBackWholeGroup(t *testing.T) {
	store := newFakeStore()
	store.insertStarted = make(chan struct{})
	store.blockInsert = true
	store.releaseInsert = make(chan struct{})
	store.failInsertCall = 2
	store.failInsertErr = errors.New("injected insert failure")
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 32, Attempts: 1})

	const followers = 3
	results := make([]Result, followers+1)
	errs := make([]error, followers+1)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0], errs[0] = batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-leader", "hash-leader"))
	}()
	<-store.insertStarted
	for i := 1; i <= followers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = batcher.Submit(context.Background(), testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
		}(i)
	}
	waitForPending(t, batcher, "group:g1", followers)
	close(store.releaseInsert)
	wg.Wait()

	if errs[0] != nil {
		t.Fatalf("leader batch must commit, got %v", errs[0])
	}
	if results[0].Row.Seq != 1 {
		t.Fatalf("leader seq = %d, want 1", results[0].Row.Seq)
	}
	for i := 1; i <= followers; i++ {
		if errs[i] == nil {
			t.Fatalf("follower %d must fail with the batch error", i)
		}
	}
	if got := store.maxSeqFor("group:g1"); got != 1 {
		t.Fatalf("max_seq = %d, want 1: the failed batch must return its reserved range", got)
	}
	if got := store.countRows(); got != 1 {
		t.Fatalf("rows = %d, want 1: a failed batch must not leave partial rows in", got)
	}
	if store.insertedRows != 1 {
		t.Fatalf("committed rows = %d, want 1", store.insertedRows)
	}
}

// TestIdempotentReplayReturnsOriginalRow: the same key+payload returns the
// ORIGINAL row and seq, consumes no new seq, and writes nothing.
func TestIdempotentReplayReturnsOriginalRow(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{})

	first, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-dup", "hash-1"))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	replay, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-dup", "hash-1"))
	if err != nil {
		t.Fatalf("replay submit: %v", err)
	}
	if !replay.Deduplicated {
		t.Fatal("replay must be marked deduplicated")
	}
	if replay.Row.MessageId != first.Row.MessageId || replay.Row.Seq != first.Row.Seq {
		t.Fatalf("replay returned %+v, want the original %+v", replay.Row, first.Row)
	}
	if store.insertedRows != 1 || store.maxSeqFor("group:g1") != 1 {
		t.Fatalf("insertedRows=%d max_seq=%d, want 1/1", store.insertedRows, store.maxSeqFor("group:g1"))
	}
}

// TestIdempotencyConflictDifferentPayload: same key, different payload hash is a
// conflict (the client reused client_msg_id for another message).
func TestIdempotencyConflictDifferentPayload(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{})

	if _, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-conflict", "hash-1")); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	_, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-conflict", "hash-2"))
	if err == nil {
		t.Fatal("expected idempotency conflict")
	}
	if code := apperror.From(err).Code; code != apperror.CodeAlreadyExists {
		t.Fatalf("code = %s, want %s", code, apperror.CodeAlreadyExists)
	}
	if store.insertedRows != 1 {
		t.Fatalf("conflicting replay wrote %d rows, want 1", store.insertedRows)
	}
}

// TestIntraBatchDuplicateSharesOneRow covers two identical sends that land in the
// SAME batch (both miss the pre-check): one row is inserted and both requests get
// it, the second as deduplicated. Without the grouping this self-collides on the
// unique index and retries forever.
func TestIntraBatchDuplicateSharesOneRow(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{})

	leader := &request{item: testItem("group:g1", "alice", "cmid-same", "hash-1"), done: make(chan struct{})}
	follower := &request{item: testItem("group:g1", "alice", "cmid-same", "hash-1"), done: make(chan struct{})}
	batcher.execute("group:g1", []*request{leader, follower})

	if leader.err != nil || follower.err != nil {
		t.Fatalf("errors: leader=%v follower=%v", leader.err, follower.err)
	}
	if leader.result.Deduplicated || !follower.result.Deduplicated {
		t.Fatalf("deduplicated flags = %v/%v, want false/true", leader.result.Deduplicated, follower.result.Deduplicated)
	}
	if leader.result.Row.MessageId != follower.result.Row.MessageId {
		t.Fatalf("intra-batch duplicate got two rows: %+v vs %+v", leader.result.Row, follower.result.Row)
	}
	if leader.result.Row.Seq != 1 || store.insertedRows != 1 || store.maxSeqFor("group:g1") != 1 {
		t.Fatalf("seq=%d insertedRows=%d max_seq=%d, want 1/1/1",
			leader.result.Row.Seq, store.insertedRows, store.maxSeqFor("group:g1"))
	}
}

// TestConcurrentDuplicateResolvedAfterUniqueViolation: a duplicate that commits
// between our SELECT and our INSERT surfaces as 23505; the batch rolls back, the
// duplicate is resolved to the original row, and the remaining rows are retried
// with a fresh (still gap-free) seq range.
func TestConcurrentDuplicateResolvedAfterUniqueViolation(t *testing.T) {
	store := newFakeStore()
	// The concurrent writer committed event 1 for cmid-b.
	store.seedAfterFind = []*model.Messages{{
		MessageId:        nextTestMessageID(),
		ClientMsgId:      "cmid-b",
		SenderAccountId:  "alice",
		ConversationId:   "group:g1",
		Seq:              1,
		ConversationType: 1,
		ContentType:      1,
		Content:          `{"text":"hello"}`,
		PayloadHash:      "hash-b",
		ServerReceivedAt: time.Now().UTC(),
	}}
	batcher := newTestBatcher(t, store, Config{Attempts: 3})

	batch := []*request{
		{item: testItem("group:g1", "alice", "cmid-a", "hash-a"), done: make(chan struct{})},
		{item: testItem("group:g1", "alice", "cmid-b", "hash-b"), done: make(chan struct{})},
		{item: testItem("group:g1", "alice", "cmid-c", "hash-c"), done: make(chan struct{})},
	}
	batcher.execute("group:g1", batch)

	for i, req := range batch {
		if req.err != nil {
			t.Fatalf("request %d: %v", i, req.err)
		}
	}
	if !batch[1].result.Deduplicated {
		t.Fatal("the concurrent duplicate must be returned as deduplicated")
	}
	if batch[1].result.Row.Seq != 1 {
		t.Fatalf("duplicate seq = %d, want the committed 1", batch[1].result.Row.Seq)
	}
	// The retried rows must occupy the NEXT contiguous range (2,3): the failed
	// attempt's range was rolled back.
	seqs := []int64{batch[0].result.Row.Seq, batch[2].result.Row.Seq}
	if seqs[0] != 2 || seqs[1] != 3 {
		t.Fatalf("retried seqs = %v, want [2 3]", seqs)
	}
	// Two rows from this batcher plus the externally committed duplicate.
	if store.insertedRows != 2 || store.countRows() != 3 || store.maxSeqFor("group:g1") != 3 {
		t.Fatalf("insertedRows=%d rows=%d max_seq=%d, want 2/3/3",
			store.insertedRows, store.countRows(), store.maxSeqFor("group:g1"))
	}
}

// TestConcurrentSameConversationSeqUnique is the concurrency contract: many
// goroutines writing one conversation produce every seq exactly once, with no
// gaps, no matter how the batcher groups them.
func TestConcurrentSameConversationSeqUnique(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 32})

	const total = 40
	seqs := make([]int64, total)
	errs := make([]error, total)
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
			if err != nil {
				errs[i] = err
				return
			}
			seqs[i] = result.Row.Seq
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
	}
	seen := make(map[int64]struct{}, total)
	for _, seq := range seqs {
		if _, duplicate := seen[seq]; duplicate {
			t.Fatalf("duplicate seq %d in %v", seq, seqs)
		}
		seen[seq] = struct{}{}
	}
	for seq := int64(1); seq <= total; seq++ {
		if _, ok := seen[seq]; !ok {
			t.Fatalf("missing seq %d in %v", seq, seqs)
		}
	}
	if got := store.maxSeqFor("group:g1"); got != total {
		t.Fatalf("max_seq = %d, want %d", got, total)
	}
}

// TestCancelledCallerIsRemovedFromQueue: a caller that gives up while its request
// is still queued must not get its row written later.
func TestCancelledCallerIsRemovedFromQueue(t *testing.T) {
	store := newFakeStore()
	store.insertStarted = make(chan struct{})
	store.blockInsert = true
	store.releaseInsert = make(chan struct{})
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond})

	var leaderResult Result
	var leaderErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		leaderResult, leaderErr = batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-leader", "hash-leader"))
	}()
	<-store.insertStarted

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := batcher.Submit(ctx, testItem("group:g1", "alice", "cmid-cancelled", "hash-cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled submit = %v, want context.Canceled", err)
	}
	close(store.releaseInsert)
	wg.Wait()

	if leaderErr != nil || leaderResult.Row.Seq != 1 {
		t.Fatalf("leader = (%+v, %v)", leaderResult.Row, leaderErr)
	}
	if store.countRows() != 1 || store.maxSeqFor("group:g1") != 1 {
		t.Fatalf("rows=%d max_seq=%d, want 1/1 (the cancelled request must not be written)",
			store.countRows(), store.maxSeqFor("group:g1"))
	}
}

// TestRunDoesNotHoldLeaderUntilQueueDrains is the latency regression guard for the
// batcher's own scheduling: a caller must be released as soon as ITS batch
// commits, even while the conversation's run is still serving later batches.
// (Running the drain loop inside the first caller's goroutine would keep that RPC
// open until the queue went idle, i.e. indefinitely under sustained load.)
func TestRunDoesNotHoldLeaderUntilQueueDrains(t *testing.T) {
	store := newFakeStore()
	store.insertStarted = make(chan struct{})
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	store.gates = map[int]chan struct{}{1: gate1, 2: gate2}
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 32})

	leaderResult := make(chan Result, 1)
	leaderErr := make(chan error, 1)
	go func() {
		result, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-leader", "hash-leader"))
		leaderResult <- result
		leaderErr <- err
	}()
	<-store.insertStarted // insert call 1 is held

	followerResult := make(chan Result, 1)
	followerErr := make(chan error, 1)
	go func() {
		result, err := batcher.Submit(context.Background(), testItem("group:g1", "alice", "cmid-follower", "hash-follower"))
		followerResult <- result
		followerErr <- err
	}()
	waitForPending(t, batcher, "group:g1", 1)

	// Release the leader's insert. The run immediately takes the follower batch and
	// parks on gate2, so the queue is NOT empty while we assert the leader.
	close(gate1)
	select {
	case err := <-leaderErr:
		if err != nil {
			t.Fatalf("leader: %v", err)
		}
		result := <-leaderResult
		if result.Row.Seq != 1 {
			t.Fatalf("leader seq = %d, want 1", result.Row.Seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader was not released while a later batch was still in flight (queue-drain coupling)")
	}

	close(gate2)
	select {
	case err := <-followerErr:
		if err != nil {
			t.Fatalf("follower: %v", err)
		}
		result := <-followerResult
		if result.Row.Seq != 2 {
			t.Fatalf("follower seq = %d, want 2", result.Row.Seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follower never completed")
	}
	if store.maxSeqFor("group:g1") != 2 {
		t.Fatalf("max_seq = %d, want 2", store.maxSeqFor("group:g1"))
	}
}
