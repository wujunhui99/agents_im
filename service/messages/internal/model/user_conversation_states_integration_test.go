//go:build integration

package model

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// These tests exercise the lazy-state SQL (INSERT ... ON CONFLICT DO NOTHING plus
// the sender read advance) against a real Postgres (16+). They are skipped unless
// DATABASE_URL / AGENTS_IM_POSTGRES_DSN is set:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/messages/internal/model/ -run States -count=1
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

// TestQuerySeqStateCountsPeerMessagesOnly pins issue #704 N1 against a real
// database: unread_count counts messages above the read watermark, inside the
// visibility window, and authored by someone other than the viewer. The batch
// query must agree with the single-conversation query for every conversation.
func TestQuerySeqStateCountsPeerMessagesOnly(t *testing.T) {
	dsn := integrationDSN()
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for model integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	states := NewUserConversationStatesModel(conn)

	uniq := time.Now().UnixNano()
	owner := fmt.Sprintf("unread-a-%d", uniq)
	peer := fmt.Sprintf("unread-b-%d", uniq)
	peer2 := fmt.Sprintf("unread-c-%d", uniq)
	first := SingleConversationID(owner, peer)
	second := SingleConversationID(owner, peer2)

	cleanup := func() {
		for _, conversationID := range []string{first, second} {
			_, _ = conn.ExecCtx(context.Background(), `delete from messages where conversation_id = $1`, conversationID)
			_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conversationID)
			_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conversationID)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	createThread := func(conversationID, userA, userB string) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, single_account_a, single_account_b)
values ($1, 1, $2, $3)
`, conversationID, userA, userB); err != nil {
			t.Fatalf("create thread %s: %v", conversationID, err)
		}
	}
	setState := func(userID, conversationID string, lastRead, visibleStart int64) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, `
insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)
values ($1, $2, $3, $4)
on conflict (account_id, conversation_id) do update
set last_read_seq = excluded.last_read_seq,
    visible_start_seq = excluded.visible_start_seq
`, userID, conversationID, lastRead, visibleStart); err != nil {
			t.Fatalf("set state %s/%s: %v", userID, conversationID, err)
		}
	}
	insertMessage := func(id, seq int64, sender, conversationID, receiver string) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, `
insert into messages (message_id, client_msg_id, sender_account_id, conversation_id, seq,
  conversation_type, receiver_account_id, content_type, content, payload_hash, client_send_time)
values ($1, $2, $3, $4, $5, 1, $6, 1, '{"text":"n1"}'::jsonb, $7, now())
`, id, fmt.Sprintf("unread-cmid-%d-%d", uniq, seq), sender, conversationID, seq, receiver, fmt.Sprintf("unread-hash-%d-%d", uniq, seq)); err != nil {
			t.Fatalf("insert message seq %d: %v", seq, err)
		}
	}
	setMaxSeq := func(conversationID string, maxSeq, lastMessageID int64) {
		t.Helper()
		if _, err := conn.ExecCtx(ctx, `
update conversation_threads
set max_seq = $2,
    last_message_id = $3,
    last_message_at = now()
where conversation_id = $1
`, conversationID, maxSeq, strconv.FormatInt(lastMessageID, 10)); err != nil {
			t.Fatalf("set max seq %s: %v", conversationID, err)
		}
	}
	query := func(userID, conversationID string) ConversationSeqState {
		t.Helper()
		state, err := states.QuerySeqState(ctx, userID, conversationID)
		if err != nil {
			t.Fatalf("QuerySeqState(%s,%s): %v", userID, conversationID, err)
		}
		return state
	}

	createThread(first, owner, peer)
	createThread(second, owner, peer2)
	setState(owner, first, 0, 0)
	setState(peer, first, 0, 0)
	setState(owner, second, 0, 0)

	// No messages yet: unread is zero and max/has_read are preserved.
	if got := query(owner, first); got.UnreadCount != 0 || got.MaxSeq != 0 || got.HasReadSeq != 0 {
		t.Fatalf("empty conversation = %+v, want max=0 read=0 unread=0", got)
	}

	// The owner's own message must not count as the owner's unread.
	msg1 := uniq
	insertMessage(msg1, 1, owner, first, peer)
	setMaxSeq(first, 1, msg1)
	if got := query(owner, first); got.UnreadCount != 0 {
		t.Fatalf("owner unread after own send = %d, want 0", got.UnreadCount)
	}
	if got := query(peer, first); got.UnreadCount != 1 {
		t.Fatalf("peer unread after owner send = %d, want 1", got.UnreadCount)
	}

	// A peer message increments the owner's unread by exactly one.
	msg2 := uniq + 1
	insertMessage(msg2, 2, peer, first, owner)
	setMaxSeq(first, 2, msg2)
	if got := query(owner, first); got.UnreadCount != 1 || got.MaxSeq != 2 {
		t.Fatalf("owner after peer send = %+v, want max=2 unread=1", got)
	}
	if got := query(peer, first); got.UnreadCount != 1 {
		t.Fatalf("peer unread after owner+own send = %d, want 1 (owner msg)", got.UnreadCount)
	}

	// mark_read to the current max zeroes the peer-only unread.
	if err := states.AdvanceLastReadSeq(ctx, owner, first, 2); err != nil {
		t.Fatalf("AdvanceLastReadSeq: %v", err)
	}
	if got := query(owner, first); got.UnreadCount != 0 || got.HasReadSeq != 2 {
		t.Fatalf("owner after mark read = %+v, want read=2 unread=0", got)
	}

	// visible_start_seq excludes older peer messages: seq 1/2 are below the
	// boundary, so only the new peer seq 3 counts.
	msg3 := uniq + 2
	insertMessage(msg3, 3, peer, first, owner)
	setMaxSeq(first, 3, msg3)
	if _, err := conn.ExecCtx(ctx, `
update user_conversation_states
set last_read_seq = 0, visible_start_seq = 3
where account_id = $1 and conversation_id = $2
`, owner, first); err != nil {
		t.Fatalf("reset owner visibility: %v", err)
	}
	if got := query(owner, first); got.UnreadCount != 1 {
		t.Fatalf("owner unread with visible_start=3 = %d, want 1", got.UnreadCount)
	}

	// A second conversation gives the batch query more than one group (and a
	// peer-only message) to compare against the single-conversation reads.
	msg4 := uniq + 3
	insertMessage(msg4, 1, peer2, second, owner)
	setMaxSeq(second, 1, msg4)
	if got := query(owner, second); got.UnreadCount != 1 {
		t.Fatalf("owner unread in second conversation = %d, want 1", got.UnreadCount)
	}

	batch, err := states.QuerySeqStates(ctx, owner, []string{first, second})
	if err != nil {
		t.Fatalf("QuerySeqStates: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("batch rows = %d, want 2", len(batch))
	}
	byID := make(map[string]ConversationSeqState, len(batch))
	for _, state := range batch {
		byID[state.ConversationID] = state
	}
	for _, conversationID := range []string{first, second} {
		single := query(owner, conversationID)
		batched, ok := byID[conversationID]
		if !ok {
			t.Fatalf("batch missing %s", conversationID)
		}
		if batched.MaxSeq != single.MaxSeq || batched.HasReadSeq != single.HasReadSeq || batched.UnreadCount != single.UnreadCount {
			t.Fatalf("batch/single mismatch for %s: batch=%+v single=%+v", conversationID, batched, single)
		}
	}
}
