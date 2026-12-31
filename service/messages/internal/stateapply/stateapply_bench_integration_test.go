//go:build integration

package stateapply_test

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/messages/internal/stateapply"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// BenchmarkApplyBatchGroupFanout measures the deferred-state write for one
// 32-event batch of a single 200-member group conversation: the shape produced by
// ~2000 fanout msg/s held in the state lane. It is deliberately implementation
// agnostic so the SAME benchmark runs on the pre-optimisation commit and on
// issue #704 state-fanout:
//
//   - before: one guarded UPDATE conversation_threads per event (32 statements);
//   - after:  one guarded UPDATE per conversation (1 statement), plus the same
//     single multi-row user_conversation_states INSERT.
//
// The first iteration creates the 200 state rows; the following ones resolve
// them with ON CONFLICT DO NOTHING, which is the steady-state cost. The thread's
// max_seq is seeded to the batch's greatest seq, so the projection UPDATE really
// writes a row (one per batch) instead of always missing its guard.
//
// Run (local Postgres with db/migrations applied):
//
//	DATABASE_URL=postgres://agents_im:pw@127.0.0.1:55455/agents_im \
//	  go test -tags integration ./service/messages/internal/stateapply/ \
//	  -run '^$' -bench BenchmarkApplyBatchGroupFanout -benchtime 200x -count 3
func BenchmarkApplyBatchGroupFanout(b *testing.B) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		b.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required")
	}
	ctx := context.Background()
	logx.Disable()
	conn := postgres.New(dsn)
	prepareBenchSchema(b, conn)

	const (
		recipients = 200
		batchSize  = 32
	)
	uniq := time.Now().UnixNano()
	conv := fmt.Sprintf("group:state-bench-%d", uniq)
	b.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conv)
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conv)
	})
	if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id, max_seq)
values ($1, 2, $2, $3)
`, conv, contractGroupID(conv), batchSize); err != nil {
		b.Fatalf("seed thread: %v", err)
	}

	users := make([]string, 0, recipients)
	for i := 0; i < recipients; i++ {
		users = append(users, fmt.Sprintf("bench_%d_usr_%03d", uniq, i))
	}
	batch := make([]pipeline.StateEvent, 0, batchSize)
	for seq := int64(1); seq <= batchSize; seq++ {
		batch = append(batch, pipeline.StateEvent{
			ConversationID: conv,
			ChatType:       model.ChatTypeGroup,
			SenderID:       users[0],
			VisibleUserIDs: users,
			Seq:            seq,
			ServerMsgID:    fmt.Sprintf("bench-%d-%d", uniq, seq),
			SendTime:       time.Unix(1700000000+seq, 0).UTC(),
		})
	}

	messages := model.NewMessagesModel(conn)
	threads := model.NewConversationThreadsModel(conn)
	states := model.NewUserConversationStatesModel(conn)
	applier := stateapply.New(messages, threads, states)

	durations := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		if err := applier.ApplyBatch(ctx, batch); err != nil {
			b.Fatalf("ApplyBatch: %v", err)
		}
		durations = append(durations, time.Since(start))
	}
	b.StopTimer()

	elapsed := b.Elapsed().Seconds()
	b.ReportMetric(float64(batchSize*b.N)/elapsed, "events/s")
	b.ReportMetric(float64(recipients*b.N)/elapsed, "rows/s")
	reportLatencyPercentiles(b, durations)
}

// BenchmarkApplyBatchManyConversations measures a batch spread over 8
// conversations x 4 events, the other common state-lane shape. Before the fold
// it still cost 32 UPDATEs; after it costs one per conversation (8).
func BenchmarkApplyBatchManyConversations(b *testing.B) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		b.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required")
	}
	ctx := context.Background()
	logx.Disable()
	conn := postgres.New(dsn)
	prepareBenchSchema(b, conn)

	const (
		conversations         = 8
		eventsPerConversation = 4
		recipients            = 200
	)
	uniq := time.Now().UnixNano()
	convs := make([]string, conversations)
	for i := range convs {
		convs[i] = fmt.Sprintf("group:state-bench-multi-%d-%d", uniq, i)
		conv := convs[i]
		b.Cleanup(func() {
			_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conv)
			_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conv)
		})
		if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id, max_seq)
values ($1, 2, $2, $3)
`, conv, contractGroupID(conv), eventsPerConversation); err != nil {
			b.Fatalf("seed thread: %v", err)
		}
	}
	users := make([]string, 0, recipients)
	for i := 0; i < recipients; i++ {
		users = append(users, fmt.Sprintf("bench_m_%d_usr_%03d", uniq, i))
	}
	batch := make([]pipeline.StateEvent, 0, conversations*eventsPerConversation)
	for seq := int64(1); seq <= eventsPerConversation; seq++ {
		for _, conv := range convs {
			batch = append(batch, pipeline.StateEvent{
				ConversationID: conv,
				ChatType:       model.ChatTypeGroup,
				SenderID:       users[0],
				VisibleUserIDs: users,
				Seq:            seq,
				ServerMsgID:    fmt.Sprintf("bench-m-%d-%s-%d", uniq, conv, seq),
				SendTime:       time.Unix(1700000000+seq, 0).UTC(),
			})
		}
	}

	messages := model.NewMessagesModel(conn)
	threads := model.NewConversationThreadsModel(conn)
	states := model.NewUserConversationStatesModel(conn)
	applier := stateapply.New(messages, threads, states)

	durations := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		if err := applier.ApplyBatch(ctx, batch); err != nil {
			b.Fatalf("ApplyBatch: %v", err)
		}
		durations = append(durations, time.Since(start))
	}
	b.StopTimer()

	elapsed := b.Elapsed().Seconds()
	b.ReportMetric(float64(len(batch)*b.N)/elapsed, "events/s")
	b.ReportMetric(float64(recipients*b.N)/elapsed, "rows/s")
	reportLatencyPercentiles(b, durations)
}

func prepareBenchSchema(b *testing.B, conn sqlx.SqlConn) {
	b.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		`create table if not exists user_conversation_states (
  id bigint generated always as identity primary key,
  account_id text not null,
  conversation_id text not null,
  last_read_seq bigint not null default 0,
  visible_start_seq bigint not null default 0,
  updated_at timestamptz not null default now(),
  constraint user_conversation_states_account_conversation_key unique (account_id, conversation_id)
)`,
		`create table if not exists conversation_threads (
  conversation_id text primary key,
  conversation_type smallint not null,
  single_account_a text not null default '',
  single_account_b text not null default '',
  group_id text not null default '',
  max_seq bigint not null default 0,
  last_message_id text not null default '',
  last_message_at timestamptz,
  updated_at timestamptz not null default now()
)`,
	} {
		if _, err := conn.ExecCtx(ctx, stmt); err != nil {
			b.Fatalf("prepare schema: %v\n%s", err, stmt)
		}
	}
}

func contractGroupID(conversationID string) string {
	for i := 0; i < len(conversationID); i++ {
		if conversationID[i] == ':' {
			return conversationID[i+1:]
		}
	}
	return conversationID
}

// reportLatencyPercentiles turns the per-op samples into p50/p95 so the report
// can compare tail latency, not just ns/op.
func reportLatencyPercentiles(b *testing.B, durations []time.Duration) {
	if len(durations) == 0 {
		return
	}
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	p := func(percent float64) time.Duration {
		index := int(float64(len(sorted)-1) * percent)
		return sorted[index]
	}
	b.ReportMetric(float64(p(0.50).Microseconds())/1000, "p50-ms")
	b.ReportMetric(float64(p(0.95).Microseconds())/1000, "p95-ms")
	b.ReportMetric(float64(p(0.99).Microseconds())/1000, "p99-ms")
}
