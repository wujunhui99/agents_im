//go:build integration

package stateapply_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/stateapply"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// TestApplyBatchLazyStatePostgres is the acceptance test for issue #704
// lazy-state: a send creates the missing state rows with ONE multi-row
// INSERT ... ON CONFLICT DO NOTHING and advances NO read pointer (the B1 fix:
// only mark_conversation_read may move has_read_seq), so a second send writes no
// state row at all. It also pins the unread semantics (new members start at
// visible_start, old members at last_read).
//
// Requires a Postgres with db/migrations applied:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/msg/rpc/internal/stateapply/ -count=1
func TestApplyBatchLazyStatePostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for msg-rpc integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	prepareSchema(t, conn)

	messages := model.NewMessagesModel(conn)
	threads := model.NewConversationThreadsModel(conn)
	states := model.NewUserConversationStatesModel(conn)
	applier := stateapply.New(messages, threads, states)

	uniq := time.Now().UnixNano()
	conv := fmt.Sprintf("group:lazy-state-it-%d", uniq)
	batchConv := fmt.Sprintf("group:lazy-state-batch-it-%d", uniq)
	singleConv := model.SingleConversationID(
		fmt.Sprintf("lazy-single-a-%d", uniq),
		fmt.Sprintf("lazy-single-b-%d", uniq),
	)
	for _, id := range []string{conv, batchConv, singleConv} {
		id := id
		t.Cleanup(func() {
			_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, id)
			_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, id)
		})
		_, _ = conn.ExecCtx(ctx, `delete from user_conversation_states where conversation_id = $1`, id)
		_, _ = conn.ExecCtx(ctx, `delete from conversation_threads where conversation_id = $1`, id)
	}

	seedThread(t, conn, conv, model.ChatTypeGroup, 1)
	event := func(conversationID string, seq int64, sender string, users ...string) pipeline.StateEvent {
		return pipeline.StateEvent{
			ConversationID: conversationID,
			ChatType:       model.ChatTypeGroup,
			SenderID:       sender,
			VisibleUserIDs: users,
			Seq:            seq,
			ServerMsgID:    fmt.Sprintf("lazy-it-msg-%d-%d", uniq, seq),
			SendTime:       time.Unix(1700000000+seq, 0).UTC(),
		}
	}

	// ---- first send: build rows for every participant, advance nobody ----
	apply(t, applier, event(conv, 1, "usr_a", "usr_a", "usr_b", "usr_c"))

	assertStateRow(t, conn, conv, "usr_a", 0, 0)
	assertStateRow(t, conn, conv, "usr_b", 0, 0)
	assertStateRow(t, conn, conv, "usr_c", 0, 0)
	assertUnread(t, conn, conv, "usr_a", 1) // sender's own message stays unread until mark_read
	assertUnread(t, conn, conv, "usr_b", 1)
	assertUnread(t, conn, conv, "usr_c", 1)
	if got := auditUsers(t, conn, conv); len(got) != 0 {
		t.Fatalf("first send updated rows for %v, want none", got)
	}
	recipientXmin := xminOf(t, conn, conv, "usr_b")

	// ---- second send: no recipient row may be written ----
	seedThread(t, conn, conv, model.ChatTypeGroup, 2)
	insBefore, updBefore := stateTableCounts(t, conn)
	apply(t, applier, event(conv, 2, "usr_a", "usr_a", "usr_b", "usr_c"))
	insAfter, updAfter := stateTableCounts(t, conn)

	assertStateRow(t, conn, conv, "usr_a", 0, 0)
	assertStateRow(t, conn, conv, "usr_b", 0, 0)
	assertStateRow(t, conn, conv, "usr_c", 0, 0)
	assertUnread(t, conn, conv, "usr_a", 2)
	assertUnread(t, conn, conv, "usr_b", 2)
	assertUnread(t, conn, conv, "usr_c", 2)

	if got := xminOf(t, conn, conv, "usr_b"); got != recipientXmin {
		t.Fatalf("recipient row was rewritten on the second send: xmin %q -> %q", recipientXmin, got)
	}
	if got := auditUsers(t, conn, conv); len(got) != 0 {
		t.Fatalf("second send updated rows for %v, want none", got)
	}
	if insAfter-insBefore != 0 {
		t.Fatalf("second send inserted %d state rows, want 0", insAfter-insBefore)
	}
	if updAfter-updBefore != 0 {
		t.Fatalf("second send updated %d state rows, want 0 (no read advance)", updAfter-updBefore)
	}

	// ---- a member added later starts at visible_start, not at seq 0 ----
	seedThread(t, conn, conv, model.ChatTypeGroup, 3)
	apply(t, applier, event(conv, 3, "usr_a", "usr_a", "usr_b", "usr_c", "usr_d"))

	assertStateRow(t, conn, conv, "usr_d", 0, 2) // seq 3 -> visible from seq 2
	assertUnread(t, conn, conv, "usr_d", 1)      // only the message that added them
	assertUnread(t, conn, conv, "usr_b", 3)      // old member counts the whole backlog
	assertUnread(t, conn, conv, "usr_a", 3)      // sender has not marked anything read

	// Replaying the same event is idempotent: no new tuple, no new row.
	usrDXmin := xminOf(t, conn, conv, "usr_d")
	insBefore, _ = stateTableCounts(t, conn)
	apply(t, applier, event(conv, 3, "usr_a", "usr_a", "usr_b", "usr_c", "usr_d"))
	insAfter, _ = stateTableCounts(t, conn)
	if insAfter-insBefore != 0 {
		t.Fatalf("replay inserted %d state rows, want 0", insAfter-insBefore)
	}
	if got := xminOf(t, conn, conv, "usr_d"); got != usrDXmin {
		t.Fatalf("replay rewrote the new member's row: xmin %q -> %q", usrDXmin, got)
	}
	assertStateRow(t, conn, conv, "usr_d", 0, 2)
	assertStateRow(t, conn, conv, "usr_a", 0, 0)

	// ---- single chat keeps visible_start_seq = 0 ----
	seedThread(t, conn, singleConv, model.ChatTypeSingle, 1)
	single := event(singleConv, 1, "usr_x", "usr_x", "usr_y")
	single.ChatType = model.ChatTypeSingle
	apply(t, applier, single)
	assertStateRow(t, conn, singleConv, "usr_x", 0, 0)
	assertStateRow(t, conn, singleConv, "usr_y", 0, 0)
	assertUnread(t, conn, singleConv, "usr_y", 1)
	singleXmin := xminOf(t, conn, singleConv, "usr_y")
	seedThread(t, conn, singleConv, model.ChatTypeSingle, 2)
	single = event(singleConv, 2, "usr_x", "usr_x", "usr_y")
	single.ChatType = model.ChatTypeSingle
	apply(t, applier, single)
	assertStateRow(t, conn, singleConv, "usr_x", 0, 0)
	assertUnread(t, conn, singleConv, "usr_y", 2)
	if got := xminOf(t, conn, singleConv, "usr_y"); got != singleXmin {
		t.Fatalf("single-chat recipient row was rewritten: xmin %q -> %q", singleXmin, got)
	}

	// ---- one batch of several events writes each user once ----
	seedThread(t, conn, batchConv, model.ChatTypeGroup, 3)
	insBefore, updBefore = stateTableCounts(t, conn)
	applyBatch(t, applier, []pipeline.StateEvent{
		event(batchConv, 1, "usr_a", "usr_a", "usr_b", "usr_c"),
		event(batchConv, 2, "usr_a", "usr_a", "usr_b", "usr_c"),
		event(batchConv, 3, "usr_a", "usr_a", "usr_b", "usr_c"),
	})
	insAfter, updAfter = stateTableCounts(t, conn)
	if insAfter-insBefore != 3 {
		t.Fatalf("batch inserted %d state rows, want 3 (one per user, not per event)", insAfter-insBefore)
	}
	if updAfter-updBefore != 0 {
		t.Fatalf("batch updated %d state rows, want 0 (no read advance)", updAfter-updBefore)
	}
	assertStateRow(t, conn, batchConv, "usr_a", 0, 0)
	assertStateRow(t, conn, batchConv, "usr_b", 0, 0)
	assertUnread(t, conn, batchConv, "usr_b", 3)
	assertUnread(t, conn, batchConv, "usr_a", 3)
	if got := auditUsers(t, conn, batchConv); len(got) != 0 {
		t.Fatalf("batch updated rows for %v, want none", got)
	}
}

// ---- helpers ---------------------------------------------------------------

func prepareSchema(t *testing.T, conn sqlx.SqlConn) {
	t.Helper()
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
		`create table if not exists state_update_audit (
  id bigint generated always as identity primary key,
  account_id text not null,
  conversation_id text not null,
  last_read_seq bigint not null
)`,
		`create or replace function record_state_update() returns trigger
language plpgsql as $$
begin
  insert into state_update_audit (account_id, conversation_id, last_read_seq)
  values (new.account_id, new.conversation_id, new.last_read_seq);
  return new;
end
$$`,
		`drop trigger if exists user_conversation_states_audit on user_conversation_states`,
		`create trigger user_conversation_states_audit
after update on user_conversation_states
for each row execute function record_state_update()`,
	} {
		if _, err := conn.ExecCtx(ctx, stmt); err != nil {
			t.Fatalf("prepare schema: %v\n%s", err, stmt)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `drop trigger if exists user_conversation_states_audit on user_conversation_states`)
	})
}

func seedThread(t *testing.T, conn sqlx.SqlConn, conversationID, chatType string, maxSeq int64) {
	t.Helper()
	ctx := context.Background()
	if chatType == model.ChatTypeSingle {
		parts := strings.SplitN(conversationID, ":", 3)
		if len(parts) != 3 {
			t.Fatalf("invalid single conversation id %q", conversationID)
		}
		if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, single_account_a, single_account_b, max_seq)
values ($1, 1, $2, $3, $4)
on conflict (conversation_id) do update set max_seq = excluded.max_seq
`, conversationID, parts[1], parts[2], maxSeq); err != nil {
			t.Fatalf("seed single thread: %v", err)
		}
		return
	}
	if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id, max_seq)
values ($1, 2, $2, $3)
on conflict (conversation_id) do update set max_seq = excluded.max_seq
`, conversationID, strings.TrimPrefix(conversationID, "group:"), maxSeq); err != nil {
		t.Fatalf("seed group thread: %v", err)
	}
}

func apply(t *testing.T, applier *stateapply.Applier, event pipeline.StateEvent) {
	t.Helper()
	if err := applier.ApplyOne(context.Background(), event); err != nil {
		t.Fatalf("ApplyOne(seq %d): %v", event.Seq, err)
	}
}

func applyBatch(t *testing.T, applier *stateapply.Applier, events []pipeline.StateEvent) {
	t.Helper()
	if err := applier.ApplyBatch(context.Background(), events); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}
}

type stateRow struct {
	LastReadSeq     int64 `db:"last_read_seq"`
	VisibleStartSeq int64 `db:"visible_start_seq"`
}

func loadStateRow(t *testing.T, conn sqlx.SqlConn, conversationID, userID string) stateRow {
	t.Helper()
	var row stateRow
	if err := conn.QueryRowCtx(context.Background(), &row, `
select last_read_seq, visible_start_seq
from user_conversation_states
where conversation_id = $1 and account_id = $2
`, conversationID, userID); err != nil {
		t.Fatalf("load state row %s/%s: %v", conversationID, userID, err)
	}
	return row
}

func assertStateRow(t *testing.T, conn sqlx.SqlConn, conversationID, userID string, lastRead, visibleStart int64) {
	t.Helper()
	row := loadStateRow(t, conn, conversationID, userID)
	if row.LastReadSeq != lastRead || row.VisibleStartSeq != visibleStart {
		t.Fatalf("%s/%s = read:%d visible:%d, want read:%d visible:%d",
			conversationID, userID, row.LastReadSeq, row.VisibleStartSeq, lastRead, visibleStart)
	}
}

// assertUnread evaluates the production formula straight in SQL:
// max_seq - greatest(last_read_seq, visible_start_seq), floored at 0.
func assertUnread(t *testing.T, conn sqlx.SqlConn, conversationID, userID string, want int64) {
	t.Helper()
	var got int64
	if err := conn.QueryRowCtx(context.Background(), &got, `
select greatest(t.max_seq - greatest(s.last_read_seq, s.visible_start_seq), 0)
from conversation_threads t
join user_conversation_states s on s.conversation_id = t.conversation_id
where t.conversation_id = $1 and s.account_id = $2
`, conversationID, userID); err != nil {
		t.Fatalf("unread %s/%s: %v", conversationID, userID, err)
	}
	if got != want {
		t.Fatalf("unread %s/%s = %d, want %d", conversationID, userID, got, want)
	}
}

// xminOf returns the row version marker: an untouched row keeps its xmin, an
// updated row gets a new one. This is the direct "no rewrite" assertion.
func xminOf(t *testing.T, conn sqlx.SqlConn, conversationID, userID string) string {
	t.Helper()
	var xmin string
	if err := conn.QueryRowCtx(context.Background(), &xmin, `
select xmin::text from user_conversation_states
where conversation_id = $1 and account_id = $2
`, conversationID, userID); err != nil {
		t.Fatalf("xmin %s/%s: %v", conversationID, userID, err)
	}
	return xmin
}

// auditUsers lists the distinct users whose state rows were updated by the test
// trigger (newest last), scoped to one conversation.
func auditUsers(t *testing.T, conn sqlx.SqlConn, conversationID string) []string {
	t.Helper()
	_, _ = conn.ExecCtx(context.Background(), `select pg_stat_force_next_flush()`)
	var users []string
	if err := conn.QueryRowsCtx(context.Background(), &users, `
select account_id
from state_update_audit
where conversation_id = $1
group by account_id
order by min(id)
`, conversationID); err != nil {
		t.Fatalf("audit users: %v", err)
	}
	return users
}

// stateTableCounts reads the cumulative insert/update tuple counters. The caller
// compares deltas around one ApplyBatch call.
func stateTableCounts(t *testing.T, conn sqlx.SqlConn) (inserts, updates int64) {
	t.Helper()
	_, _ = conn.ExecCtx(context.Background(), `select pg_stat_force_next_flush()`)
	var row struct {
		Inserts int64 `db:"n_tup_ins"`
		Updates int64 `db:"n_tup_upd"`
	}
	if err := conn.QueryRowCtx(context.Background(), &row, `
select coalesce(n_tup_ins, 0) as n_tup_ins, coalesce(n_tup_upd, 0) as n_tup_upd
from pg_stat_user_tables where schemaname = 'public' and relname = 'user_conversation_states'
`); err != nil {
		t.Fatalf("pg_stat_user_tables: %v", err)
	}
	return row.Inserts, row.Updates
}
