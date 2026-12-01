//go:build integration

package model

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// These tests exercise the lazy-state SQL (INSERT ... ON CONFLICT DO NOTHING plus
// the sender read advance) against a real Postgres (16+). They are skipped unless
// DATABASE_URL / AGENTS_IM_POSTGRES_DSN is set:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/msg/rpc/internal/model/ -run States -count=1
func integrationDSN() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	return os.Getenv("AGENTS_IM_POSTGRES_DSN")
}

func TestInsertStatesPostgres(t *testing.T) {
	dsn := integrationDSN()
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for model integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	if _, err := conn.ExecCtx(ctx, `
create table if not exists user_conversation_states (
  id bigint generated always as identity primary key,
  account_id text not null,
  conversation_id text not null,
  last_read_seq bigint not null default 0,
  visible_start_seq bigint not null default 0,
  updated_at timestamptz not null default now(),
  constraint user_conversation_states_account_conversation_key unique (account_id, conversation_id)
)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	const conversationID = "group:lazy-state-model-it"
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conversationID)
	})
	if _, err := conn.ExecCtx(ctx, `delete from user_conversation_states where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("clean conversation: %v", err)
	}
	states := NewUserConversationStatesModel(conn)

	// First insert: rows are created with last_read_seq = 0 and the caller's
	// visible_start_seq.
	if err := states.InsertStates(ctx, []StateInsert{
		{UserID: "usr_a", ConversationID: conversationID, VisibleStartSeq: 4},
		{UserID: "usr_b", ConversationID: conversationID, VisibleStartSeq: 4},
	}); err != nil {
		t.Fatalf("InsertStates: %v", err)
	}

	type row struct {
		AccountID       string `db:"account_id"`
		LastReadSeq     int64  `db:"last_read_seq"`
		VisibleStartSeq int64  `db:"visible_start_seq"`
		Xmin            string `db:"xmin"`
	}
	read := func() map[string]row {
		t.Helper()
		var rows []row
		if err := conn.QueryRowsCtx(ctx, &rows, `select account_id, last_read_seq, visible_start_seq, xmin::text as xmin from user_conversation_states where conversation_id = $1`, conversationID); err != nil {
			t.Fatalf("query rows: %v", err)
		}
		out := make(map[string]row, len(rows))
		for _, r := range rows {
			out[r.AccountID] = r
		}
		return out
	}

	before := read()
	if len(before) != 2 {
		t.Fatalf("rows after first insert = %d, want 2", len(before))
	}
	for _, user := range []string{"usr_a", "usr_b"} {
		if before[user].VisibleStartSeq != 4 || before[user].LastReadSeq != 0 {
			t.Fatalf("%s = %+v, want visible=4 read=0", user, before[user])
		}
	}

	// A second insert for the same keys must be a DO NOTHING: the values stay and
	// the row gets no new tuple version (xmin unchanged).
	if err := states.InsertStates(ctx, []StateInsert{
		{UserID: "usr_a", ConversationID: conversationID, VisibleStartSeq: 99},
		{UserID: "usr_b", ConversationID: conversationID, VisibleStartSeq: 99},
	}); err != nil {
		t.Fatalf("InsertStates(replay): %v", err)
	}
	afterReplay := read()
	for _, user := range []string{"usr_a", "usr_b"} {
		if afterReplay[user] != before[user] {
			t.Fatalf("%s changed on DO NOTHING replay: before=%+v after=%+v", user, before[user], afterReplay[user])
		}
	}

	// The sender's read pointer advances monotonically and never rewinds.
	if err := states.AdvanceReadSeq(ctx, "usr_a", conversationID, 5); err != nil {
		t.Fatalf("AdvanceReadSeq(5): %v", err)
	}
	if err := states.AdvanceReadSeq(ctx, "usr_a", conversationID, 3); err != nil {
		t.Fatalf("AdvanceReadSeq(3): %v", err)
	}
	afterAdvance := read()
	if afterAdvance["usr_a"].LastReadSeq != 5 {
		t.Fatalf("usr_a last_read_seq = %d, want 5 (never rewinds)", afterAdvance["usr_a"].LastReadSeq)
	}
	if afterAdvance["usr_a"].VisibleStartSeq != 4 {
		t.Fatalf("usr_a visible_start_seq = %d, want 4 (untouched)", afterAdvance["usr_a"].VisibleStartSeq)
	}
	if afterAdvance["usr_b"].LastReadSeq != 0 {
		t.Fatalf("recipient usr_b last_read_seq = %d, want 0 (never advanced by a send)", afterAdvance["usr_b"].LastReadSeq)
	}

	// AdvanceReadSeq updates only existing rows: a missing user stays missing.
	if err := states.AdvanceReadSeq(ctx, "usr_missing", conversationID, 7); err != nil {
		t.Fatalf("AdvanceReadSeq(missing): %v", err)
	}
	if _, ok := read()["usr_missing"]; ok {
		t.Fatal("AdvanceReadSeq created a row for a missing user")
	}

	// Rows are chunked under the bind-parameter limit: one call can carry more
	// rows than one statement.
	bulkConversation := conversationID + "-bulk"
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, bulkConversation)
	})
	bulk := make([]StateInsert, stateInsertChunkRows+1)
	for i := range bulk {
		bulk[i] = StateInsert{
			UserID:          fmt.Sprintf("bulk-%05d", i),
			ConversationID:  bulkConversation,
			VisibleStartSeq: 0,
		}
	}
	if err := states.InsertStates(ctx, bulk); err != nil {
		t.Fatalf("InsertStates(%d rows): %v", len(bulk), err)
	}
	var bulkCount int
	if err := conn.QueryRowCtx(ctx, &bulkCount, `select count(*) from user_conversation_states where conversation_id = $1`, bulkConversation); err != nil {
		t.Fatalf("count bulk rows: %v", err)
	}
	if bulkCount != len(bulk) {
		t.Fatalf("bulk rows = %d, want %d", bulkCount, len(bulk))
	}
}
