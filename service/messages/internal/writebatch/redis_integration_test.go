//go:build integration

package writebatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/seqalloc"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// These tests exercise the real Redis INCRBY allocator together with the real
// Postgres batch transaction. They need both DATABASE_URL (migrations applied)
// and a Redis reachable at REDIS_ADDR (default 127.0.0.1:6379, password
// REDIS_PASSWORD, DB REDIS_DB):
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	REDIS_ADDR=127.0.0.1:6379 \
//	  go test -tags integration ./service/messages/internal/writebatch/ -run RedisSeq -count=1

func redisIntegrationAddr(t *testing.T) (addr, password string, db int) {
	t.Helper()
	addr = os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = os.Getenv("AGENTS_IM_REDIS_ADDR")
	}
	if addr == "" {
		t.Skip("REDIS_ADDR is required for the Redis seq allocator integration tests")
	}
	password = os.Getenv("REDIS_PASSWORD")
	fmt.Sscanf(os.Getenv("REDIS_DB"), "%d", &db)
	return addr, password, db
}

func newRedisIntegrationAllocator(t *testing.T) *seqalloc.Redis {
	t.Helper()
	addr, password, db := redisIntegrationAddr(t)
	prefix := fmt.Sprintf("agents_im:test:seq:%d:", time.Now().UnixNano())
	allocator, err := seqalloc.NewRedis(seqalloc.RedisConfig{Addr: addr, Password: password, DB: db, KeyPrefix: prefix})
	if err != nil {
		t.Fatalf("new redis allocator: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := allocator.Ping(ctx); err != nil {
		_ = allocator.Close()
		t.Skipf("redis at %s is not reachable: %v", addr, err)
	}
	_ = prefix
	return allocator
}

func newRedisIntegrationEnv(t *testing.T, allocator SeqAllocator, fallback bool, messages model.MessagesModel) (*integrationEnv, *Batcher) {
	t.Helper()
	conn := postgres.New(integrationDSN(t))
	if messages == nil {
		messages = model.NewMessagesModel(conn)
	}
	threads := model.NewConversationThreadsModel(conn)
	batcher, err := New(messages, threads, Config{
		Window:               3 * time.Millisecond,
		MaxBatch:             32,
		SeqAllocator:         allocator,
		SeqAllocatorFallback: fallback,
	})
	if err != nil {
		t.Fatalf("new batcher: %v", err)
	}
	env := &integrationEnv{store: conn, messages: messages, threads: threads}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = conn.ExecCtx(ctx, `delete from messages where conversation_id like $1`, integrationConversationPrefix+"%")
		_, _ = conn.ExecCtx(ctx, `delete from conversation_threads where conversation_id like $1`, integrationConversationPrefix+"%")
	})
	return env, batcher
}

// TestRedisSeqIntegrationTwoInstances proves the multi-instance contract with
// two Batchers (two connections, like two replicas) sharing one Redis counter:
// 200 sends split across both instances get 200 distinct, contiguous seqs.
func TestRedisSeqIntegrationTwoInstances(t *testing.T) {
	allocator := newRedisIntegrationAllocator(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := allocator.Cleanup(ctx); err != nil {
			t.Logf("cleanup: %v", err)
		}
		_ = allocator.Close()
	})

	envA, batcherA := newRedisIntegrationEnv(t, allocator, false, nil)
	// A second Batcher on a second connection is the closest local stand-in for
	// a second messages replica: same Redis counter, same Postgres table.
	_, batcherB := newRedisIntegrationEnv(t, allocator, false, nil)
	_ = envA

	conversationID := integrationConversationPrefix + "rs-two-instances"
	const perInstance = 100

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seqs []int64
		errs []error
	)
	submit := func(batcher *Batcher, instance, i int) {
		defer wg.Done()
		result, err := batcher.Submit(context.Background(),
			integrationItem(conversationID, "usr_it", fmt.Sprintf("cmid-%d-%d", instance, i), fmt.Sprintf("hash-%d-%d", instance, i)))
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			errs = append(errs, err)
			return
		}
		seqs = append(seqs, result.Row.Seq)
	}
	for i := 0; i < perInstance; i++ {
		wg.Add(2)
		go submit(batcherA, 0, i)
		go submit(batcherB, 1, i)
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("submit errors: %v", errs[:min(len(errs), 5)])
	}
	if len(seqs) != 2*perInstance {
		t.Fatalf("got %d seqs, want %d", len(seqs), 2*perInstance)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	for i, seq := range seqs {
		if want := int64(i + 1); seq != want {
			t.Fatalf("sorted seq[%d] = %d, want %d (duplicate or gap)", i, seq, want)
		}
	}

	// max_seq must be the greatest written seq, and every written row must be
	// inside [1, max_seq] (the pull/unread boundary).
	var maxSeq, rowCount, greatest int64
	if err := envA.store.QueryRowCtx(context.Background(), &maxSeq,
		`select max_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("read max_seq: %v", err)
	}
	if err := envA.store.QueryRowCtx(context.Background(), &rowCount,
		`select count(*) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if err := envA.store.QueryRowCtx(context.Background(), &greatest,
		`select coalesce(max(seq), 0) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("max written seq: %v", err)
	}
	if maxSeq != 2*perInstance || rowCount != 2*perInstance || greatest != maxSeq {
		t.Fatalf("max_seq=%d rows=%d greatest=%d, want %d/%d/%d", maxSeq, rowCount, greatest, 2*perInstance, 2*perInstance, 2*perInstance)
	}
}

// TestRedisSeqIntegrationReplayDoesNotConsume checks the idempotent replay
// against real SQL: the second submit returns the original row and the Redis
// counter does not move.
func TestRedisSeqIntegrationReplayDoesNotConsume(t *testing.T) {
	allocator := newRedisIntegrationAllocator(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = allocator.Cleanup(ctx)
		_ = allocator.Close()
	})
	_, batcher := newRedisIntegrationEnv(t, allocator, false, nil)

	conversationID := integrationConversationPrefix + "rs-replay"
	item := integrationItem(conversationID, "usr_it", "cmid-replay", "hash-replay")
	first, err := batcher.Submit(context.Background(), item)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	replay, err := batcher.Submit(context.Background(), item)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Deduplicated || replay.Row.Seq != first.Row.Seq {
		t.Fatalf("replay = dedup %v seq %d, want dedup true seq %d", replay.Deduplicated, replay.Row.Seq, first.Row.Seq)
	}
	counter, err := allocator.Client().Get(context.Background(), allocator.Key(conversationID)).Int64()
	if err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if counter != 1 {
		t.Fatalf("counter = %d, want 1 (replay must not consume a seq)", counter)
	}
}

// failingInsertMessages fails the Nth multi-row insert, simulating a Postgres
// write failure after the Redis range was consumed.
type failingInsertMessages struct {
	model.MessagesModel
	calls  *atomic.Int64
	failAt int64
	err    error
}

func (m *failingInsertMessages) WithSession(session sqlx.Session) model.MessagesModel {
	return &failingInsertMessages{MessagesModel: m.MessagesModel.WithSession(session), calls: m.calls, failAt: m.failAt, err: m.err}
}

func (m *failingInsertMessages) InsertBatchReturning(ctx context.Context, rows []*model.Messages) ([]*model.Messages, error) {
	if m.calls.Add(1) == m.failAt {
		return nil, m.err
	}
	return m.MessagesModel.InsertBatchReturning(ctx, rows)
}

// TestRedisSeqIntegrationInsertFailureLeavesHole proves the documented hole
// behavior against real SQL: the failed batch's seq is consumed but max_seq does
// not advance, and the next batch jumps over it.
func TestRedisSeqIntegrationInsertFailureLeavesHole(t *testing.T) {
	allocator := newRedisIntegrationAllocator(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = allocator.Cleanup(ctx)
		_ = allocator.Close()
	})

	conversationID := integrationConversationPrefix + "rs-hole"
	baseMessages := model.NewMessagesModel(postgres.New(integrationDSN(t)))
	failing := &failingInsertMessages{MessagesModel: baseMessages, calls: &atomic.Int64{}, failAt: 2, err: errors.New("simulated insert failure")}
	env, batcher := newRedisIntegrationEnv(t, allocator, false, failing)

	if _, err := batcher.Submit(context.Background(), integrationItem(conversationID, "usr_it", "cmid-1", "hash-1")); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if _, err := batcher.Submit(context.Background(), integrationItem(conversationID, "usr_it", "cmid-2", "hash-2")); err == nil {
		t.Fatal("second submit must fail (simulated INSERT failure)")
	}
	// Keep failing counters out of the third call.
	failing.failAt = -1

	third, err := batcher.Submit(context.Background(), integrationItem(conversationID, "usr_it", "cmid-3", "hash-3"))
	if err != nil {
		t.Fatalf("third submit: %v", err)
	}
	if third.Row.Seq != 3 {
		t.Fatalf("third seq = %d, want 3 (seq 2 is a hole)", third.Row.Seq)
	}

	var maxSeq, rowCount, greatest int64
	if err := env.store.QueryRowCtx(context.Background(), &maxSeq,
		`select max_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("read max_seq: %v", err)
	}
	if err := env.store.QueryRowCtx(context.Background(), &rowCount,
		`select count(*) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if err := env.store.QueryRowCtx(context.Background(), &greatest,
		`select coalesce(max(seq), 0) from messages where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("max written seq: %v", err)
	}
	if maxSeq != 3 || greatest != 3 || rowCount != 2 {
		t.Fatalf("max_seq=%d greatest=%d rows=%d, want 3/3/2 (a hole at 2, max_seq = written watermark)", maxSeq, greatest, rowCount)
	}

	counter, err := allocator.Client().Get(context.Background(), allocator.Key(conversationID)).Int64()
	if err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if counter != 3 {
		t.Fatalf("counter = %d, want 3 (the failed range is not rolled back)", counter)
	}
}

// TestRedisSeqIntegrationFallbackReconciles checks the fallback with real Redis:
// while INCRBY fails (we point the allocator at a closed client) the batch is
// written from Postgres; the counter reconciliation happens on the real client.
func TestRedisSeqIntegrationFallbackReconciles(t *testing.T) {
	allocator := newRedisIntegrationAllocator(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = allocator.Cleanup(ctx)
		_ = allocator.Close()
	})

	conversationID := integrationConversationPrefix + "rs-fallback"
	// A reachable client for SyncAtLeast, but Allocate goes through a broken
	// wrapper so the first attempt fails and the fallback path runs.
	broken := &brokenAllocateRedis{Redis: allocator, err: errors.New("simulated INCRBY failure")}
	_, batcher := newRedisIntegrationEnv(t, broken, true, nil)

	first, err := batcher.Submit(context.Background(), integrationItem(conversationID, "usr_it", "cmid-1", "hash-1"))
	if err != nil {
		t.Fatalf("fallback submit: %v", err)
	}
	if first.Row.Seq != 1 {
		t.Fatalf("fallback seq = %d, want 1", first.Row.Seq)
	}
	counter, err := allocator.Client().Get(context.Background(), allocator.Key(conversationID)).Int64()
	if err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if counter != 1 {
		t.Fatalf("counter after fallback = %d, want 1 (reconciled to the PG watermark)", counter)
	}
}

// brokenAllocateRedis fails Allocate but keeps a working SyncAtLeast.
type brokenAllocateRedis struct {
	*seqalloc.Redis
	err error
}

func (b *brokenAllocateRedis) Allocate(context.Context, string, int) (int64, error) {
	return 0, b.err
}
