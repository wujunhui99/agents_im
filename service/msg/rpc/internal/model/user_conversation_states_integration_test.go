//go:build integration

package model

import (
	"context"
	"os"
	"testing"

	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// These tests exercise upsertStateQuery against a real Postgres (16+). They are
// skipped unless DATABASE_URL / AGENTS_IM_POSTGRES_DSN is set:
//
//	DATABASE_URL=postgres://postgres:pg@127.0.0.1:55499/postgres \
//	  go test -tags integration ./service/msg/rpc/internal/model/ -run StateUpsert -count=1
func integrationDSN() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	return os.Getenv("AGENTS_IM_POSTGRES_DSN")
}

func TestUpsertStatesPostgres(t *testing.T) {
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
	if _, err := conn.ExecCtx(ctx, `truncate user_conversation_states`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	states := NewUserConversationStatesModel(conn)
	upsert := func(rows ...StateUpsert) {
		t.Helper()
		if err := states.UpsertStates(ctx, rows); err != nil {
			t.Fatalf("UpsertStates: %v", err)
		}
	}

	// New rows: sender carries both the visible boundary and the read pointer.
	upsert(
		StateUpsert{UserID: "usr_a", ConversationID: "group:g1", LastReadSeq: 5, VisibleStartSeq: 4, ReadAdvanceSeq: 5},
		StateUpsert{UserID: "usr_b", ConversationID: "group:g1", LastReadSeq: 4, VisibleStartSeq: 4, ReadAdvanceSeq: 0},
	)
	// A later visible-only write must not advance last_read_seq or move visible_start_seq.
	upsert(StateUpsert{UserID: "usr_b", ConversationID: "group:g1", LastReadSeq: 9, VisibleStartSeq: 9, ReadAdvanceSeq: 0})
	// Replaying/out-of-order writes must never rewind the read pointer.
	upsert(StateUpsert{UserID: "usr_a", ConversationID: "group:g1", LastReadSeq: 3, VisibleStartSeq: 2, ReadAdvanceSeq: 3})
	// An existing row whose sender advance is older than the batch's visible start
	// still advances to its own seq (insert value and conflict value differ).
	upsert(StateUpsert{UserID: "usr_c", ConversationID: "group:g1", LastReadSeq: 0, VisibleStartSeq: 4, ReadAdvanceSeq: 0})
	upsert(StateUpsert{UserID: "usr_c", ConversationID: "group:g1", LastReadSeq: 6, VisibleStartSeq: 6, ReadAdvanceSeq: 5})

	type row struct {
		AccountID       string `db:"account_id"`
		LastReadSeq     int64  `db:"last_read_seq"`
		VisibleStartSeq int64  `db:"visible_start_seq"`
	}
	var rows []row
	if err := conn.QueryRowsCtx(ctx, &rows, `select account_id, last_read_seq, visible_start_seq from user_conversation_states order by account_id`); err != nil {
		t.Fatalf("query: %v", err)
	}
	want := []row{
		{AccountID: "usr_a", LastReadSeq: 5, VisibleStartSeq: 4},
		{AccountID: "usr_b", LastReadSeq: 4, VisibleStartSeq: 4},
		{AccountID: "usr_c", LastReadSeq: 5, VisibleStartSeq: 4},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %+v", rows, want)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
}
