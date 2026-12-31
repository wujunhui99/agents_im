//go:build integration

package logic_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/logic"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// TestMarkReadCreatesMissingStateRow covers the lazy-state read-path requirement:
// when a user has no user_conversation_states row yet (for example because the
// send path has not projected it), markRead still creates the row and zeroes the
// unread count. The single-chat repair path (RepairDirect) is what materialises
// it; group rows are guaranteed by the send path.
func TestMarkReadCreatesMissingStateRow(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for messages integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	svcCtx := &svc.ServiceContext{
		Messages: model.NewMessagesModel(conn),
		Threads:  model.NewConversationThreadsModel(conn),
		States:   model.NewUserConversationStatesModel(conn),
	}

	uniq := time.Now().UnixNano()
	sender := fmt.Sprintf("markread-it-sender-%d", uniq)
	receiver := fmt.Sprintf("markread-it-receiver-%d", uniq)
	convID := model.SingleConversationID(sender, receiver)
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, convID)
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, convID)
	})
	if _, err := conn.ExecCtx(ctx, `delete from user_conversation_states where conversation_id = $1`, convID); err != nil {
		t.Fatalf("clean states: %v", err)
	}
	if _, err := conn.ExecCtx(ctx, `delete from conversation_threads where conversation_id = $1`, convID); err != nil {
		t.Fatalf("clean thread: %v", err)
	}

	// A single-chat thread with one written seq and no state rows at all.
	if _, err := conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, single_account_a, single_account_b, max_seq)
values ($1, 1, $2, $3, 1)
`, convID, sender, receiver); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	var stateRows int
	if err := conn.QueryRowCtx(ctx, &stateRows, `select count(*) from user_conversation_states where conversation_id = $1`, convID); err != nil {
		t.Fatalf("count states: %v", err)
	}
	if stateRows != 0 {
		t.Fatalf("seeded %d state rows, want 0", stateRows)
	}

	mark, err := logic.NewMarkConversationAsReadLogic(ctx, svcCtx).MarkConversationAsRead(&msg.MarkConversationAsReadRequest{
		UserId:         receiver,
		ConversationId: convID,
		HasReadSeq:     1,
	})
	if err != nil {
		t.Fatalf("MarkConversationAsRead: %v", err)
	}
	if !mark.Updated || mark.UnreadCount != 0 || mark.HasReadSeq != 1 || mark.MaxSeq != 1 {
		t.Fatalf("mark read = updated:%v read:%d max:%d unread:%d, want true/1/1/0",
			mark.Updated, mark.HasReadSeq, mark.MaxSeq, mark.UnreadCount)
	}

	var row struct {
		LastReadSeq     int64 `db:"last_read_seq"`
		VisibleStartSeq int64 `db:"visible_start_seq"`
	}
	if err := conn.QueryRowCtx(ctx, &row, `
select last_read_seq, visible_start_seq
from user_conversation_states
where conversation_id = $1 and account_id = $2
`, convID, receiver); err != nil {
		t.Fatalf("missing state row was not created: %v", err)
	}
	if row.LastReadSeq != 1 || row.VisibleStartSeq != 0 {
		t.Fatalf("created row = read:%d visible:%d, want read:1 visible:0", row.LastReadSeq, row.VisibleStartSeq)
	}

	// Repeating the same watermark is a no-op (and still reports unread 0).
	again, err := logic.NewMarkConversationAsReadLogic(ctx, svcCtx).MarkConversationAsRead(&msg.MarkConversationAsReadRequest{
		UserId:         receiver,
		ConversationId: convID,
		HasReadSeq:     1,
	})
	if err != nil {
		t.Fatalf("MarkConversationAsRead(replay): %v", err)
	}
	if again.Updated || again.UnreadCount != 0 {
		t.Fatalf("replayed mark read = updated:%v unread:%d, want false/0", again.Updated, again.UnreadCount)
	}
}
