package writebatch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/zeromicro/go-zero/core/stores/sqlx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// ---- in-memory data layer -------------------------------------------------
//
// fakeStore emulates the two properties the batcher depends on:
//   - the conversation row lock serialises seq allocation (here: one mutex);
//   - a failed transaction leaves no row and gives the seq range back (here:
//     rows inserted inside the transaction are deleted and both watermarks
//     restored).
//
// It keeps the two columns the real schema has: maxSeq is the greatest WRITTEN
// seq (advanced by AdvanceMaxSeq / AllocateSeqRange inside the batch
// transaction) and reservedSeq is the reserved upper bound (advanced by
// ReserveSeqRange). The fake also bumps reservedSeq in AllocateSeqRange so the
// "reserved >= max" assertion holds even for the legacy path; the real
// AllocateSeqRange only moves max_seq.
//
// Externally committed rows (the "concurrent duplicate" in the idempotency-race
// test) are injected through seedExternal and survive the rollback, exactly like
// a row committed by a different connection.

type fakeStore struct {
	mu           sync.Mutex
	rows         map[string]*model.Messages
	maxSeq       map[string]int64
	reservedSeq  map[string]int64
	insertCalls  int
	insertedRows int
	seqAllocCall int
	reserveCalls int
	advanceCalls int
	ensureCalls  int
	findCalls    int
	maxBatch     int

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
		rows:        map[string]*model.Messages{},
		maxSeq:      map[string]int64{},
		reservedSeq: map[string]int64{},
	}
}

func fakeRowKey(senderID, clientMsgID string) string { return senderID + "\x00" + clientMsgID }

// fakeTx holds the per-transaction bookkeeping the fake needs for rollback.
// Transactions may run concurrently (the batcher runs one per conversation), so
// this state must not live on the store.
type fakeTx struct {
	inserted []string
	// seqRange records AllocateSeqRange increments: they advance BOTH watermarks.
	seqRange map[string]int64
	// reserved records ReserveSeqRange increments: reserved_seq only.
	reserved map[string]int64
	// advanced records AdvanceMaxSeq: the value it set, plus the prior value.
	advanced     map[string]int64
	advancedPrev map[string]int64
}

type fakeTxKey struct{}

func txFromContext(ctx context.Context) *fakeTx {
	tx, _ := ctx.Value(fakeTxKey{}).(*fakeTx)
	return tx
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
	if s.maxSeq[row.ConversationId] > s.reservedSeq[row.ConversationId] {
		s.reservedSeq[row.ConversationId] = s.maxSeq[row.ConversationId]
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
	tx := &fakeTx{
		seqRange:     map[string]int64{},
		reserved:     map[string]int64{},
		advanced:     map[string]int64{},
		advancedPrev: map[string]int64{},
	}
	txctx := context.WithValue(ctx, fakeTxKey{}, tx)

	err := fn(txctx, nil)

	if err != nil {
		f.store.mu.Lock()
		for _, key := range tx.inserted {
			delete(f.store.rows, key)
			f.store.insertedRows--
		}
		// Give back only this transaction's reservation; a row committed by
		// another transaction (seedExternal) keeps its seq. AllocateSeqRange
		// advanced max_seq and reserved_seq together, ReserveSeqRange advanced
		// reserved_seq only, AdvanceMaxSeq moved max_seq to its greatest value.
		for conversationID, allocated := range tx.seqRange {
			f.store.maxSeq[conversationID] -= allocated
			f.store.reservedSeq[conversationID] -= allocated
		}
		for conversationID, reserved := range tx.reserved {
			f.store.reservedSeq[conversationID] -= reserved
		}
		for conversationID, advanced := range tx.advanced {
			if f.store.maxSeq[conversationID] == advanced {
				f.store.maxSeq[conversationID] = tx.advancedPrev[conversationID]
			}
		}
		f.store.mu.Unlock()
	}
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

func (f *fakeMessages) InsertBatchReturning(ctx context.Context, rows []*model.Messages) ([]*model.Messages, error) {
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
		if tx := txFromContext(ctx); tx != nil {
			tx.inserted = append(tx.inserted, key)
		}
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

// EnsureConversation mirrors `insert ... on conflict do nothing`.
func (f *fakeThreads) EnsureConversation(context.Context, string, model.UpsertConversationParams) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.ensureCalls++
	return nil
}

// AllocateSeqRange (segments off, or the legacy path) advances max_seq by count.
func (f *fakeThreads) AllocateSeqRange(ctx context.Context, conversationID string, _ model.UpsertConversationParams, count int) (int64, error) {
	if count <= 0 {
		return 0, errors.New("count must be positive")
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.seqAllocCall++
	f.store.maxSeq[conversationID] += int64(count)
	if f.store.maxSeq[conversationID] > f.store.reservedSeq[conversationID] {
		f.store.reservedSeq[conversationID] = f.store.maxSeq[conversationID]
	}
	if tx := txFromContext(ctx); tx != nil {
		tx.seqRange[conversationID] += int64(count)
	}
	return f.store.maxSeq[conversationID], nil
}

// ReserveSeqRange mirrors `reserved_seq = greatest(reserved_seq, max_seq) + count`
// and returns the new reserved upper bound. It does NOT touch max_seq.
func (f *fakeThreads) ReserveSeqRange(ctx context.Context, conversationID string, count int) (int64, error) {
	if count <= 0 {
		return 0, errors.New("count must be positive")
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.reserveCalls++
	if f.store.maxSeq[conversationID] > f.store.reservedSeq[conversationID] {
		f.store.reservedSeq[conversationID] = f.store.maxSeq[conversationID]
	}
	f.store.reservedSeq[conversationID] += int64(count)
	if tx := txFromContext(ctx); tx != nil {
		tx.reserved[conversationID] += int64(count)
	}
	return f.store.reservedSeq[conversationID], nil
}

// AdvanceMaxSeq mirrors `max_seq = greatest(max_seq, $2)`.
func (f *fakeThreads) AdvanceMaxSeq(ctx context.Context, conversationID string, seq int64) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.advanceCalls++
	if tx := txFromContext(ctx); tx != nil {
		if _, recorded := tx.advanced[conversationID]; !recorded {
			tx.advancedPrev[conversationID] = f.store.maxSeq[conversationID]
		}
	}
	if seq > f.store.maxSeq[conversationID] {
		f.store.maxSeq[conversationID] = seq
	}
	if tx := txFromContext(ctx); tx != nil {
		tx.advanced[conversationID] = f.store.maxSeq[conversationID]
	}
	return nil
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

// ---- seq segments (issue #704, WriteBatch.SegmentSize) ---------------------

// executeTestBatches writes count messages as explicit batches of batchSize
// through the normal execute path (no goroutines, so seq order is
// deterministic). Message/client-msg ids start at from.
func executeTestBatches(t *testing.T, batcher *Batcher, conversationID string, from, count, batchSize int) []Result {
	t.Helper()
	results := make([]Result, 0, count)
	for start := 0; start < count; start += batchSize {
		end := start + batchSize
		if end > count {
			end = count
		}
		batch := make([]*request, 0, end-start)
		for i := start; i < end; i++ {
			batch = append(batch, &request{
				item: testItem(conversationID, "alice",
					fmt.Sprintf("cmid-%d", from+i), fmt.Sprintf("hash-%d", from+i)),
				done: make(chan struct{}),
			})
		}
		batcher.execute(conversationID, batch)
		for i, req := range batch {
			if req.err != nil {
				t.Fatalf("batch request %d (from %d): %v", i, from, req.err)
			}
			results = append(results, req.result)
		}
	}
	return results
}

func (s *fakeStore) seqAllocCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seqAllocCall
}

func (s *fakeStore) reserveSeqCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reserveCalls
}

// reservedSeqFor returns the reserved upper bound (may exceed the last written
// seq; it is the segment high-water mark).
func (s *fakeStore) reservedSeqFor(conversationID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reservedSeq[conversationID]
}

// requireWrittenWatermark asserts the invariant the read paths depend on:
// max_seq is the greatest committed seq of the conversation (no reserved
// headroom) and reserved_seq never falls below it.
func (s *fakeStore) requireWrittenWatermark(t *testing.T, conversationID string) {
	t.Helper()
	seqs := s.seqsFor(conversationID)
	var want int64
	if len(seqs) > 0 {
		want = seqs[len(seqs)-1]
	}
	if got := s.maxSeqFor(conversationID); got != want {
		t.Fatalf("max_seq = %d, want %d (greatest written seq, no reserved headroom)", got, want)
	}
	if got := s.reservedSeqFor(conversationID); got < want {
		t.Fatalf("reserved_seq = %d, want >= max_seq %d", got, want)
	}
}

// seqsFor returns the seqs committed for a conversation, ascending.
func (s *fakeStore) seqsFor(conversationID string) []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	seqs := make([]int64, 0, len(s.rows))
	for _, row := range s.rows {
		if row.ConversationId == conversationID {
			seqs = append(seqs, row.Seq)
		}
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	return seqs
}

// TestSegmentAllocationCoversManyBatches: with SegmentSize=100 three batches of
// 10 need ONE seq reservation, and the ACKs carry the real contiguous seqs
// 1..30. max_seq is the last WRITTEN seq (30), reserved_seq the block high (100).
func TestSegmentAllocationCoversManyBatches(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32})

	results := executeTestBatches(t, batcher, "group:seg", 0, 30, 10)

	if got := store.reserveSeqCalls(); got != 1 {
		t.Fatalf("ReserveSeqRange calls = %d, want 1 (one 100-seq segment covers 30 messages)", got)
	}
	if got := store.seqAllocCalls(); got != 0 {
		t.Fatalf("AllocateSeqRange calls = %d, want 0 (segments must not advance max_seq directly)", got)
	}
	if got := store.insertCalls; got != 3 {
		t.Fatalf("insert calls = %d, want 3 (one multi-row insert per batch)", got)
	}
	for i, result := range results {
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}
	// max_seq stays the written watermark (30); the reserved headroom lives in
	// reserved_seq (100) and must never be read as "last message".
	if got := store.maxSeqFor("group:seg"); got != 30 {
		t.Fatalf("max_seq = %d, want 30 (greatest written seq, not the reserved high)", got)
	}
	if got := store.reservedSeqFor("group:seg"); got != 100 {
		t.Fatalf("reserved_seq = %d, want 100 (reserved segment high)", got)
	}
	store.requireWrittenWatermark(t, "group:seg")
	if got := store.countRows(); got != 30 {
		t.Fatalf("rows = %d, want 30", got)
	}
}

// TestSegmentMaxSeqTracksEveryBatch checks the invariant after EVERY batch while
// a block is still open: max_seq equals that batch's greatest written seq, so
// unreadCount / lastMessage / markRead never see reserved headroom.
func TestSegmentMaxSeqTracksEveryBatch(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32})

	for batch := 1; batch <= 5; batch++ {
		results := executeTestBatches(t, batcher, "group:track", (batch-1)*7, 7, 7)
		if got := store.maxSeqFor("group:track"); got != results[len(results)-1].Row.Seq {
			t.Fatalf("batch %d: max_seq = %d, want %d (batch tail)", batch, got, results[len(results)-1].Row.Seq)
		}
		if got := store.reservedSeqFor("group:track"); got != 100 {
			t.Fatalf("batch %d: reserved_seq = %d, want 100", batch, got)
		}
		store.requireWrittenWatermark(t, "group:track")
	}
}

// TestSegmentFailedBatchRestoresBothWatermarks: a batch that reserved a block and
// then failed to insert must roll the reservation back too, so max_seq does not
// move, reserved_seq does not leak a block, and the retry gets the same seqs.
func TestSegmentFailedBatchRestoresBothWatermarks(t *testing.T) {
	store := newFakeStore()
	store.failInsertCall = 1
	store.failInsertErr = errors.New("injected insert failure")
	batcher := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32, Attempts: 1})

	if _, err := batcher.Submit(context.Background(), testItem("group:rb", "alice", "cmid-rb-1", "hash-rb-1")); err == nil {
		t.Fatal("first submit must fail with the injected insert error")
	}
	if got := store.maxSeqFor("group:rb"); got != 0 {
		t.Fatalf("max_seq = %d, want 0: a rolled-back batch must not advance the written watermark", got)
	}
	if got := store.reservedSeqFor("group:rb"); got != 0 {
		t.Fatalf("reserved_seq = %d, want 0: a rolled-back batch must return its block", got)
	}
	if got := store.countRows(); got != 0 {
		t.Fatalf("rows = %d, want 0", got)
	}

	// The retry reserves again from the same point: the failed block is not lost.
	result, err := batcher.Submit(context.Background(), testItem("group:rb", "alice", "cmid-rb-2", "hash-rb-2"))
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if result.Row.Seq != 1 {
		t.Fatalf("retry seq = %d, want 1 (the failed reservation was released)", result.Row.Seq)
	}
	if got := store.maxSeqFor("group:rb"); got != 1 {
		t.Fatalf("max_seq = %d, want 1", got)
	}
	if got := store.reservedSeqFor("group:rb"); got != 100 {
		t.Fatalf("reserved_seq = %d, want 100", got)
	}
	store.requireWrittenWatermark(t, "group:rb")
}

// TestSegmentRefillsAfterExhaustion: filling all 100 seqs of the first segment
// closes it; the next batch allocates a second segment and continues at 101.
func TestSegmentRefillsAfterExhaustion(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32})

	first := executeTestBatches(t, batcher, "group:seg", 0, 100, 10)
	if got := store.reserveSeqCalls(); got != 1 {
		t.Fatalf("ReserveSeqRange calls after 100 messages = %d, want 1", got)
	}
	second := executeTestBatches(t, batcher, "group:seg", 100, 10, 10)

	if got := store.reserveSeqCalls(); got != 2 {
		t.Fatalf("ReserveSeqRange calls after 110 messages = %d, want 2 (second segment)", got)
	}
	if got := first[99].Row.Seq; got != 100 {
		t.Fatalf("last seq of the first segment = %d, want 100", got)
	}
	for i, result := range second {
		if want := int64(101 + i); result.Row.Seq != want {
			t.Fatalf("second segment message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}
	if got := store.maxSeqFor("group:seg"); got != 110 {
		t.Fatalf("max_seq = %d, want 110 (last written seq)", got)
	}
	if got := store.reservedSeqFor("group:seg"); got != 200 {
		t.Fatalf("reserved_seq = %d, want 200", got)
	}
}

// TestSegmentsDisabledAllocatesPerBatch: SegmentSize=0 keeps the pre-segment
// behaviour byte-for-byte: one allocation per batch, contiguous seqs, max_seq =
// last written seq.
func TestSegmentsDisabledAllocatesPerBatch(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{MaxBatch: 32}) // SegmentSize defaults to 0

	results := executeTestBatches(t, batcher, "group:off", 0, 30, 10)

	if got := store.seqAllocCalls(); got != 3 {
		t.Fatalf("AllocateSeqRange calls = %d, want 3 (one per batch when segments are off)", got)
	}
	for i, result := range results {
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}
	if got := store.maxSeqFor("group:off"); got != 30 {
		t.Fatalf("max_seq = %d, want 30 (no reservation beyond the last batch)", got)
	}
	if got := store.reservedSeqFor("group:off"); got != 30 {
		t.Fatalf("reserved_seq = %d, want 30 (segments off: both watermarks move together)", got)
	}
	if got := store.reserveSeqCalls(); got != 0 {
		t.Fatalf("ReserveSeqRange calls = %d, want 0 when segments are off", got)
	}
}

// TestSegmentRestartLeavesHoles simulates a process exit with an unconsumed
// segment: the in-memory block (31..100) is dropped, the restart reserves a new
// segment and writes 101..110. Seqs are unique and increasing, with a hole.
func TestSegmentRestartLeavesHoles(t *testing.T) {
	store := newFakeStore()
	beforeRestart := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32})
	first := executeTestBatches(t, beforeRestart, "group:restart", 0, 30, 10)
	if first[len(first)-1].Row.Seq != 30 {
		t.Fatalf("last seq before restart = %d, want 30", first[len(first)-1].Row.Seq)
	}

	// A new Batcher over the same store: the old process's in-memory segment is
	// gone, exactly as after a crash (seq state lives only in this process).
	afterRestart := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32})
	second := executeTestBatches(t, afterRestart, "group:restart", 30, 10, 10)

	if got := store.reserveSeqCalls(); got != 2 {
		t.Fatalf("ReserveSeqRange calls = %d, want 2 (a new segment after restart)", got)
	}
	for i, result := range second {
		if want := int64(101 + i); result.Row.Seq != want {
			t.Fatalf("post-restart message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}
	seqs := store.seqsFor("group:restart")
	if len(seqs) != 40 {
		t.Fatalf("committed rows = %d, want 40", len(seqs))
	}
	unique := make(map[int64]struct{}, len(seqs))
	for i, seq := range seqs {
		if i > 0 && seq <= seqs[i-1] {
			t.Fatalf("seqs not increasing: %v", seqs)
		}
		unique[seq] = struct{}{}
	}
	if len(unique) != len(seqs) {
		t.Fatalf("duplicate seq in %v", seqs)
	}
	for seq := int64(31); seq <= 100; seq++ {
		if _, ok := unique[seq]; ok {
			t.Fatalf("seq %d must have been wasted by the restart (hole)", seq)
		}
	}
	// The hole lives in the seq stream (and in reserved_seq); max_seq still
	// tracks the greatest written seq, so read paths are unaffected by the
	// wasted block.
	if got := store.maxSeqFor("group:restart"); got != 110 {
		t.Fatalf("max_seq = %d, want 110 (last written seq after restart)", got)
	}
	if got := store.reservedSeqFor("group:restart"); got != 200 {
		t.Fatalf("reserved_seq = %d, want 200 (both blocks reserved)", got)
	}
	store.requireWrittenWatermark(t, "group:restart")
}

// TestSegmentLeftoverIsAbandoned: when the block's remainder cannot cover the
// next batch it is abandoned (holes) instead of splitting the batch across two
// blocks, so every batch still gets contiguous seqs.
func TestSegmentLeftoverIsAbandoned(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 10, MaxBatch: 10})

	first := executeTestBatches(t, batcher, "group:leftover", 0, 6, 6)
	second := executeTestBatches(t, batcher, "group:leftover", 6, 6, 6)

	if got := store.reserveSeqCalls(); got != 2 {
		t.Fatalf("ReserveSeqRange calls = %d, want 2 (6 does not fit the 4 left)", got)
	}
	if first[5].Row.Seq != 6 || second[0].Row.Seq != 11 {
		t.Fatalf("seqs = %d..%d then %d.., want 1..6 then 11..", first[0].Row.Seq, first[5].Row.Seq, second[0].Row.Seq)
	}
	if got := store.seqsFor("group:leftover"); len(got) != 12 {
		t.Fatalf("rows = %v, want 12 rows", got)
	}
	if got := store.maxSeqFor("group:leftover"); got != 16 {
		t.Fatalf("max_seq = %d, want 16 (last written seq; the abandoned 7..10 are a reserved hole)", got)
	}
	if got := store.reservedSeqFor("group:leftover"); got != 20 {
		t.Fatalf("reserved_seq = %d, want 20", got)
	}
}

// TestSegmentSmallerThanBatchFallsBack is the defence for a misconfigured size
// (the service config rejects SegmentSize < MaxBatch, the package still works):
// a batch that does not fit one block uses the per-batch allocation.
func TestSegmentSmallerThanBatchFallsBack(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 4, MaxBatch: 32})

	results := executeTestBatches(t, batcher, "group:tiny", 0, 10, 10)

	if got := store.reserveSeqCalls(); got != 1 {
		t.Fatalf("ReserveSeqRange calls = %d, want 1 (per-batch fallback reserves exactly one batch)", got)
	}
	if got := store.seqAllocCalls(); got != 0 {
		t.Fatalf("AllocateSeqRange calls = %d, want 0 (the fallback still keeps max_seq written-only)", got)
	}
	for i, result := range results {
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}
	if got := store.maxSeqFor("group:tiny"); got != 10 {
		t.Fatalf("max_seq = %d, want 10", got)
	}
	if got := store.reservedSeqFor("group:tiny"); got != 10 {
		t.Fatalf("reserved_seq = %d, want 10 (per-batch reservation equals the batch)", got)
	}
}

// TestSegmentsAreIndependentPerConversation: concurrent writers of different
// conversations each reserve their own segment; no seq leaks across
// conversations and each one still gets 1..N.
func TestSegmentsAreIndependentPerConversation(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{SegmentSize: 100, MaxBatch: 32, Window: time.Millisecond})

	const conversations = 4
	const perConversation = 9
	seqs := make([][]int64, conversations)
	errs := make([][]error, conversations)
	var wg sync.WaitGroup
	for c := 0; c < conversations; c++ {
		conversationID := fmt.Sprintf("group:seg-%d", c)
		seqs[c] = make([]int64, perConversation)
		errs[c] = make([]error, perConversation)
		for i := 0; i < perConversation; i++ {
			wg.Add(1)
			go func(c, i int, conversationID string) {
				defer wg.Done()
				result, err := batcher.Submit(context.Background(), testItem(
					conversationID, "alice",
					fmt.Sprintf("cmid-%d-%d", c, i), fmt.Sprintf("hash-%d-%d", c, i)))
				if err != nil {
					errs[c][i] = err
					return
				}
				seqs[c][i] = result.Row.Seq
			}(c, i, conversationID)
		}
	}
	wg.Wait()

	for c := 0; c < conversations; c++ {
		conversationID := fmt.Sprintf("group:seg-%d", c)
		seen := make(map[int64]struct{}, perConversation)
		for i, err := range errs[c] {
			if err != nil {
				t.Fatalf("conversation %d submit %d: %v", c, i, err)
			}
			seen[seqs[c][i]] = struct{}{}
		}
		for seq := int64(1); seq <= perConversation; seq++ {
			if _, ok := seen[seq]; !ok {
				t.Fatalf("conversation %d missing seq %d in %v", c, seq, seqs[c])
			}
		}
		if got := store.maxSeqFor(conversationID); got != perConversation {
			t.Fatalf("conversation %d max_seq = %d, want %d (last written seq)", c, got, perConversation)
		}
		if got := store.reservedSeqFor(conversationID); got != 100 {
			t.Fatalf("conversation %d reserved_seq = %d, want 100", c, got)
		}
	}
	if got := store.reserveSeqCalls(); got != conversations {
		t.Fatalf("ReserveSeqRange calls = %d, want %d (one segment per conversation)", got, conversations)
	}
}

// TestSubmitBatchCommitsGroupInOrder: one conversation's stream batch is queued
// atomically and committed FIFO — a single multi-row transaction when it fits the
// batch cap, seqs assigned in the order the entries were read.
func TestSubmitBatchCommitsGroupInOrder(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{Window: 50 * time.Millisecond, MaxBatch: 32})

	items := make([]Item, 5)
	for i := range items {
		items[i] = testItem("group:g1", "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i))
	}

	start := time.Now()
	results, err := batcher.SubmitBatch(context.Background(), items)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("submit batch: %v", err)
	}
	if elapsed >= 25*time.Millisecond {
		t.Fatalf("batch submitted alone waited %s; the growth window must not be paid by an idle group", elapsed)
	}
	if len(results) != len(items) {
		t.Fatalf("results = %d, want %d", len(results), len(items))
	}
	for i, result := range results {
		if result.Deduplicated {
			t.Fatalf("result %d deduplicated on first submit", i)
		}
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("result %d seq = %d, want %d (input order)", i, result.Row.Seq, want)
		}
	}
	if store.insertCalls != 1 || store.insertedRows != len(items) {
		t.Fatalf("insertCalls=%d insertedRows=%d, want 1/%d (one multi-row insert)", store.insertCalls, store.insertedRows, len(items))
	}
	if got := store.maxSeqFor("group:g1"); got != int64(len(items)) {
		t.Fatalf("max_seq = %d, want %d", got, len(items))
	}
}

// TestSubmitBatchIdempotentReplay: replaying the same group (the stream's
// at-least-once redelivery) returns the original rows with Deduplicated=true and
// writes no new row or seq.
func TestSubmitBatchIdempotentReplay(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{Window: time.Millisecond, MaxBatch: 32})

	items := []Item{
		testItem("group:g1", "alice", "cmid-1", "hash-1"),
		testItem("group:g1", "alice", "cmid-2", "hash-2"),
	}
	first, err := batcher.SubmitBatch(context.Background(), items)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	originalIDs := []int64{first[0].Row.MessageId, first[1].Row.MessageId}

	replayed, err := batcher.SubmitBatch(context.Background(), items)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if store.insertedRows != 2 {
		t.Fatalf("insertedRows = %d, want 2 (replay must not insert)", store.insertedRows)
	}
	for i, result := range replayed {
		if !result.Deduplicated {
			t.Fatalf("replay %d not deduplicated", i)
		}
		if result.Row.MessageId != originalIDs[i] {
			t.Fatalf("replay %d returned message_id %d, want original %d", i, result.Row.MessageId, originalIDs[i])
		}
		if result.Row.Seq != int64(i+1) {
			t.Fatalf("replay %d seq = %d, want original %d", i, result.Row.Seq, i+1)
		}
	}
	if got := store.maxSeqFor("group:g1"); got != 2 {
		t.Fatalf("max_seq = %d, want 2 (replay must not consume seqs)", got)
	}
}

// TestSubmitBatchRejectsMixedConversations: a batch must be one conversation, so
// the seq range and the conversation lock are well defined.
func TestSubmitBatchRejectsMixedConversations(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{})

	_, err := batcher.SubmitBatch(context.Background(), []Item{
		testItem("group:g1", "alice", "cmid-1", "hash-1"),
		testItem("group:g2", "alice", "cmid-2", "hash-2"),
	})
	if err == nil {
		t.Fatal("mixed-conversation batch must be rejected")
	}
	if store.insertedRows != 0 {
		t.Fatalf("insertedRows = %d, want 0", store.insertedRows)
	}
}

// TestSubmitBatchEmptyIsNoOp keeps the consumer's empty-group path free of SQL.
func TestSubmitBatchEmptyIsNoOp(t *testing.T) {
	store := newFakeStore()
	batcher := newTestBatcher(t, store, Config{})
	results, err := batcher.SubmitBatch(context.Background(), nil)
	if err != nil || results != nil {
		t.Fatalf("empty batch = (%v, %v), want (nil, nil)", results, err)
	}
	if store.insertCalls != 0 {
		t.Fatalf("insertCalls = %d, want 0", store.insertCalls)
	}
}
