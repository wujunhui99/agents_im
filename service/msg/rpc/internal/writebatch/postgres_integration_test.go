//go:build integration

package writebatch

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// These tests exercise the real SQL (row-locking UPDATE ... RETURNING + multi-row
// INSERT ... RETURNING + unique index) against a Postgres instance. They are
// skipped unless DATABASE_URL / AGENTS_IM_POSTGRES_DSN points at a database with
// db/migrations applied:
//
//	DATABASE_URL=postgres://agents:agents@127.0.0.1:55432/agents_im_test \
//	  go test -tags integration ./service/msg/rpc/internal/writebatch/ -count=1

const integrationConversationPrefix = "group:it-wb-"

type insertCounters struct {
	mu        sync.Mutex
	calls     int
	maxBatch  int
	batches   []int
	blockOnce sync.Once

	insertStarted chan struct{}
	releaseInsert chan struct{}
}

func (c *insertCounters) record(size int) {
	c.mu.Lock()
	c.calls++
	if size > c.maxBatch {
		c.maxBatch = size
	}
	c.batches = append(c.batches, size)
	started := c.insertStarted
	release := c.releaseInsert
	c.mu.Unlock()

	if started != nil {
		c.blockOnce.Do(func() { close(started) })
	}
	if release != nil {
		<-release
	}
}

func (c *insertCounters) snapshot() (calls, maxBatch int, batches []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls, c.maxBatch, append([]int(nil), c.batches...)
}

// countingMessages wraps the real model so a test can observe how many rows each
// multi-row INSERT carried (i.e. that batching really reached the database).
type countingMessages struct {
	model.MessagesModel
	counters *insertCounters
}

func (m *countingMessages) WithSession(session sqlx.Session) model.MessagesModel {
	return &countingMessages{MessagesModel: m.MessagesModel.WithSession(session), counters: m.counters}
}

func (m *countingMessages) InsertBatchReturning(ctx context.Context, rows []*model.Messages) ([]*model.Messages, error) {
	m.counters.record(len(rows))
	return m.MessagesModel.InsertBatchReturning(ctx, rows)
}

func integrationDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for writebatch integration tests")
	}
	return dsn
}

type integrationEnv struct {
	store    sqlx.SqlConn
	messages model.MessagesModel
	threads  model.ConversationThreadsModel
}

func newIntegrationEnv(t *testing.T, counters *insertCounters) *integrationEnv {
	t.Helper()
	conn := postgres.New(integrationDSN(t))
	base := model.NewMessagesModel(conn)
	var messages model.MessagesModel = base
	if counters != nil {
		messages = &countingMessages{MessagesModel: base, counters: counters}
	}
	env := &integrationEnv{
		store:    conn,
		messages: messages,
		threads:  model.NewConversationThreadsModel(conn),
	}
	t.Cleanup(func() {
		// Best effort: remove only the rows these tests created.
		_, _ = conn.ExecCtx(context.Background(), `delete from messages where conversation_id like $1`, integrationConversationPrefix+"%")
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id like $1`, integrationConversationPrefix+"%")
	})
	return env
}

var integrationMessageID int64 = time.Now().UnixNano()

func nextIntegrationMessageID() int64 { return atomic.AddInt64(&integrationMessageID, 1) }

func integrationItem(conversationID, senderID, clientMsgID, payloadHash string) Item {
	return Item{
		Row: &model.Messages{
			MessageId:        nextIntegrationMessageID(),
			ClientMsgId:      clientMsgID,
			SenderAccountId:  senderID,
			ConversationId:   conversationID,
			ConversationType: 2,
			GroupId:          conversationID[len("group:"):],
			ContentType:      1,
			Content:          `{"text":"hello"}`,
			PayloadHash:      payloadHash,
			ClientSendTime:   sql.NullTime{Time: time.Now().UTC(), Valid: true},
		},
		Conversation: model.UpsertConversationParams{
			ChatType: model.ChatTypeGroup,
			GroupID:  conversationID[len("group:"):],
		},
	}
}

func newIntegrationBatcher(t *testing.T, env *integrationEnv, cfg Config) *Batcher {
	t.Helper()
	batcher, err := New(env.messages, env.threads, cfg)
	if err != nil {
		t.Fatalf("new batcher: %v", err)
	}
	return batcher
}

func conversationSeqState(t *testing.T, env *integrationEnv, conversationID string) (rows int, minSeq, maxSeq, threadMaxSeq int64) {
	t.Helper()
	ctx := context.Background()
	if err := env.store.QueryRowCtx(ctx, &rows, `select count(*) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if rows == 0 {
		return 0, 0, 0, 0
	}
	if err := env.store.QueryRowCtx(ctx, &minSeq, `select min(seq) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("min seq: %v", err)
	}
	if err := env.store.QueryRowCtx(ctx, &maxSeq, `select max(seq) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("max seq: %v", err)
	}
	if err := env.store.QueryRowCtx(ctx, &threadMaxSeq, `select max_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("thread max_seq: %v", err)
	}
	return rows, minSeq, maxSeq, threadMaxSeq
}

// TestPostgresBatchAllocatesContiguousSeqAndMultiRowInsert drives concurrent
// sends for one conversation and asserts the real SQL outcome: one seq per row,
// contiguous from 1, conversation_threads.max_seq == count, and at least one
// multi-row INSERT (proving the batch path, not N single-row inserts).
func TestPostgresBatchAllocatesContiguousSeqAndMultiRowInsert(t *testing.T) {
	counters := &insertCounters{
		insertStarted: make(chan struct{}),
		releaseInsert: make(chan struct{}),
	}
	env := newIntegrationEnv(t, counters)
	batcher := newIntegrationBatcher(t, env, Config{Window: time.Millisecond, MaxBatch: 32})

	conversationID := fmt.Sprintf("%s%d", integrationConversationPrefix, time.Now().UnixNano())
	const total = 8

	var ready sync.WaitGroup
	ready.Add(total)
	results := make([]Result, total)
	errs := make([]error, total)
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ready.Done()
			ready.Wait()
			results[i], errs[i] = batcher.Submit(context.Background(), integrationItem(
				conversationID, "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
		}(i)
	}
	// Let the first transaction start and park; the remaining sends queue up
	// behind it and become one follow-up batch.
	select {
	case <-counters.insertStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first insert never started")
	}
	time.Sleep(50 * time.Millisecond)
	close(counters.releaseInsert)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
	}
	seen := make(map[int64]struct{}, total)
	for i, result := range results {
		if result.Row.Seq <= 0 {
			t.Fatalf("submit %d got seq %d", i, result.Row.Seq)
		}
		if _, duplicate := seen[result.Row.Seq]; duplicate {
			t.Fatalf("duplicate seq %d", result.Row.Seq)
		}
		seen[result.Row.Seq] = struct{}{}
	}
	for seq := int64(1); seq <= total; seq++ {
		if _, ok := seen[seq]; !ok {
			t.Fatalf("missing seq %d", seq)
		}
	}

	rows, minSeq, maxSeq, threadMaxSeq := conversationSeqState(t, env, conversationID)
	if rows != total || minSeq != 1 || maxSeq != total {
		t.Fatalf("messages rows=%d min=%d max=%d, want %d/1/%d", rows, minSeq, maxSeq, total, total)
	}
	if threadMaxSeq != total {
		t.Fatalf("conversation_threads.max_seq = %d, want %d", threadMaxSeq, total)
	}

	calls, maxBatch, batches := counters.snapshot()
	if maxBatch < 2 {
		t.Fatalf("largest INSERT carried %d row(s) (%v); the batch path must reach the database as a multi-row INSERT", maxBatch, batches)
	}
	if calls >= total {
		t.Fatalf("insert calls = %d for %d messages, want fewer (batching)", calls, total)
	}
	t.Logf("insert calls=%d max_batch=%d batches=%v", calls, maxBatch, batches)
}

// TestPostgresIdempotentReplayAndConflict covers the unique index contract:
// replay returns the original row (no new seq), a conflicting payload is
// ALREADY_EXISTS, and exactly one row exists.
func TestPostgresIdempotentReplayAndConflict(t *testing.T) {
	env := newIntegrationEnv(t, nil)
	batcher := newIntegrationBatcher(t, env, Config{})
	conversationID := fmt.Sprintf("%s%d", integrationConversationPrefix, time.Now().UnixNano())

	first, err := batcher.Submit(context.Background(), integrationItem(conversationID, "alice", "cmid-1", "hash-1"))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	replay, err := batcher.Submit(context.Background(), integrationItem(conversationID, "alice", "cmid-1", "hash-1"))
	if err != nil {
		t.Fatalf("replay submit: %v", err)
	}
	if !replay.Deduplicated || replay.Row.MessageId != first.Row.MessageId || replay.Row.Seq != first.Row.Seq {
		t.Fatalf("replay = (%+v dedup=%v), want original (%+v)", replay.Row, replay.Deduplicated, first.Row)
	}
	_, err = batcher.Submit(context.Background(), integrationItem(conversationID, "alice", "cmid-1", "hash-2"))
	if err == nil {
		t.Fatal("expected idempotency conflict")
	}
	if code := apperror.From(err).Code; code != apperror.CodeAlreadyExists {
		t.Fatalf("conflict code = %s, want %s", code, apperror.CodeAlreadyExists)
	}

	rows, minSeq, maxSeq, threadMaxSeq := conversationSeqState(t, env, conversationID)
	if rows != 1 || minSeq != 1 || maxSeq != 1 || threadMaxSeq != 1 {
		t.Fatalf("rows=%d min=%d max=%d thread_max=%d, want 1/1/1/1 (a replay must not consume a seq)",
			rows, minSeq, maxSeq, threadMaxSeq)
	}
}

// TestPostgresConcurrentSameConversationSeqUnique is the acceptance test for
// "并发同会话 seq 唯一": 16 concurrent sends over 4 senders in one conversation
// must produce exactly seq 1..16 with no duplicate and no gap.
func TestPostgresConcurrentSameConversationSeqUnique(t *testing.T) {
	env := newIntegrationEnv(t, nil)
	batcher := newIntegrationBatcher(t, env, Config{Window: time.Millisecond, MaxBatch: 32})
	conversationID := fmt.Sprintf("%s%d", integrationConversationPrefix, time.Now().UnixNano())

	const total = 16
	senders := []string{"alice", "bob", "carol", "dave"}
	seqs := make([]int64, total)
	errs := make([]error, total)
	var start sync.WaitGroup
	start.Add(1)
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start.Wait()
			sender := senders[i%len(senders)]
			result, err := batcher.Submit(context.Background(), integrationItem(
				conversationID, sender, fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i)))
			errs[i] = err
			if err == nil {
				seqs[i] = result.Row.Seq
			}
		}(i)
	}
	start.Done()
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

	rows, minSeq, maxSeq, threadMaxSeq := conversationSeqState(t, env, conversationID)
	if rows != total || minSeq != 1 || maxSeq != total || threadMaxSeq != total {
		t.Fatalf("rows=%d min=%d max=%d thread_max=%d, want %d/1/%d/%d",
			rows, minSeq, maxSeq, threadMaxSeq, total, total, total)
	}
}

// TestPostgresFailedBatchRollsBackRowsAndSeq forces one INSERT to violate the
// messages primary key (two rows sharing message_id). The whole batch must roll
// back: no row, and the reserved seq range must be reusable by the next batch.
func TestPostgresFailedBatchRollsBackRowsAndSeq(t *testing.T) {
	env := newIntegrationEnv(t, nil)
	batcher := newIntegrationBatcher(t, env, Config{Attempts: 1})
	conversationID := fmt.Sprintf("%s%d", integrationConversationPrefix, time.Now().UnixNano())

	sharedID := nextIntegrationMessageID()
	first := integrationItem(conversationID, "alice", "cmid-a", "hash-a")
	first.Row.MessageId = sharedID
	second := integrationItem(conversationID, "alice", "cmid-b", "hash-b")
	second.Row.MessageId = sharedID // primary-key collision inside the batch

	batch := []*request{
		{item: first, done: make(chan struct{})},
		{item: second, done: make(chan struct{})},
	}
	batcher.execute(conversationID, batch)

	if batch[0].err == nil || batch[1].err == nil {
		t.Fatalf("both requests must fail with the batch error, got %v / %v", batch[0].err, batch[1].err)
	}
	rows, _, maxSeq, threadMaxSeq := conversationSeqState(t, env, conversationID)
	if rows != 0 || maxSeq != 0 || threadMaxSeq != 0 {
		t.Fatalf("after a failed batch rows=%d max=%d thread_max=%d, want 0/0/0", rows, maxSeq, threadMaxSeq)
	}

	// The next batch reuses seq 1: the failed one did not burn the range.
	result, err := batcher.Submit(context.Background(), integrationItem(conversationID, "alice", "cmid-c", "hash-c"))
	if err != nil {
		t.Fatalf("submit after failed batch: %v", err)
	}
	if result.Row.Seq != 1 {
		t.Fatalf("seq after failed batch = %d, want 1 (no gap)", result.Row.Seq)
	}
}

// TestPostgresFindByIdempotencyKeys checks the batched idempotency lookup that
// replaces N single-key SELECTs.
func TestPostgresFindByIdempotencyKeys(t *testing.T) {
	env := newIntegrationEnv(t, nil)
	conversationID := fmt.Sprintf("%s%d", integrationConversationPrefix, time.Now().UnixNano())

	ctx := context.Background()
	batcher := newIntegrationBatcher(t, env, Config{})
	for i := 0; i < 2; i++ {
		if _, err := batcher.Submit(ctx, integrationItem(conversationID, "alice", fmt.Sprintf("cmid-%d", i), fmt.Sprintf("hash-%d", i))); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	found, err := env.messages.FindByIdempotencyKeys(ctx, []model.IdempotencyKey{
		{SenderID: "alice", ClientMsgID: "cmid-0"},
		{SenderID: "alice", ClientMsgID: "cmid-1"},
		{SenderID: "alice", ClientMsgID: "missing"},
		{SenderID: "bob", ClientMsgID: "cmid-0"},
	})
	if err != nil {
		t.Fatalf("find by keys: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("found %d keys, want 2: %v", len(found), found)
	}
	if found[model.IdempotencyKey{SenderID: "alice", ClientMsgID: "cmid-0"}].Seq != 1 ||
		found[model.IdempotencyKey{SenderID: "alice", ClientMsgID: "cmid-1"}].Seq != 2 {
		t.Fatalf("unexpected seqs in %+v", found)
	}
}
