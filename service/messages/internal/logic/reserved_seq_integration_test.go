//go:build integration

package logic_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"

	"github.com/wujunhui99/agents_im/service/messages/internal/logic"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/messages/internal/stateapply"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
)

// 号段开启时读路径的集成验证（issue #704：reserved_seq 与 max_seq 拆分）。
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 db/migrations 的库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/messages/internal/logic/ -count=1
//
// 写路径用真实的 writebatch.Batcher（SegmentSize=100）写 7 条消息，派生状态用真实
// 的 stateapply.Applier 落库，然后断言读路径只看 max_seq（最大已写 seq）：
//   - seq 状态里的 maxSeq / unreadCount / lastMessage 是 7 条已写消息，不是 100 的
//     预留上界；
//   - markRead 的上界是 max_seq（7），预留上界（100）被拒绝；
//   - 会话末条在号段开启时正常更新（UpdateAfterMessage 的 max_seq = seq 命中）。
func TestSegmentReadPathsUseWrittenMaxSeq(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for messages integration tests")
	}

	conn := postgres.New(dsn)
	messages := model.NewMessagesModel(conn)
	threads := model.NewConversationThreadsModel(conn)
	states := model.NewUserConversationStatesModel(conn)
	svcCtx := &svc.ServiceContext{Messages: messages, Threads: threads, States: states}

	ctx := context.Background()
	uniq := time.Now().UnixNano()
	sender := fmt.Sprintf("msgit-reserved-sender-%d", uniq)
	receiver := fmt.Sprintf("msgit-reserved-receiver-%d", uniq)
	conversationID := model.SingleConversationID(sender, receiver)
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from messages where conversation_id = $1`, conversationID)
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conversationID)
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conversationID)
	})

	batcher, err := writebatch.New(messages, threads, writebatch.Config{SegmentSize: 100, MaxBatch: 32})
	if err != nil {
		t.Fatalf("new batcher: %v", err)
	}
	applier := stateapply.New(messages, threads, states)

	const total = 7
	results := make([]writebatch.Result, 0, total)
	for i := 0; i < total; i++ {
		result, err := batcher.Submit(ctx, writebatch.Item{
			Row: &model.Messages{
				MessageId:         uniq + int64(i),
				ClientMsgId:       fmt.Sprintf("msgit-reserved-cmid-%d", i),
				SenderAccountId:   sender,
				ConversationId:    conversationID,
				ConversationType:  1,
				ReceiverAccountId: receiver,
				ContentType:       1,
				Content:           `{"text":"hello reserved seq"}`,
				PayloadHash:       fmt.Sprintf("msgit-reserved-hash-%d", i),
				ClientSendTime:    sql.NullTime{Time: time.Now().UTC(), Valid: true},
			},
			Conversation: model.UpsertConversationParams{
				ChatType:    model.ChatTypeSingle,
				SingleUserA: sender,
				SingleUserB: receiver,
			},
		})
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
		results = append(results, result)
	}
	for i, result := range results {
		if want := int64(i + 1); result.Row.Seq != want {
			t.Fatalf("message %d seq = %d, want %d", i, result.Row.Seq, want)
		}
	}

	// 派生状态（可见位 / 已读位 / 会话末条）按真实的 stateapply 路径落库。
	for _, result := range results {
		event := pipeline.StateEvent{
			ConversationID: conversationID,
			ChatType:       model.ChatTypeSingle,
			SenderID:       sender,
			VisibleUserIDs: []string{sender, receiver},
			Seq:            result.Row.Seq,
			ServerMsgID:    strconv.FormatInt(result.Row.MessageId, 10),
			SendTime:       result.Row.ClientSendTime.Time,
		}
		if err := applier.ApplyOne(ctx, event); err != nil {
			t.Fatalf("apply state seq %d: %v", result.Row.Seq, err)
		}
	}

	// 两个水位：max_seq 是已写（7），reserved_seq 是预留上界（100）。
	var maxSeq, reservedSeq int64
	if err := conn.QueryRowCtx(ctx, &maxSeq, `select max_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("read max_seq: %v", err)
	}
	if err := conn.QueryRowCtx(ctx, &reservedSeq, `select reserved_seq from conversation_threads where conversation_id = $1`, conversationID); err != nil {
		t.Fatalf("read reserved_seq: %v", err)
	}
	if maxSeq != total {
		t.Fatalf("max_seq = %d, want %d (greatest written seq)", maxSeq, total)
	}
	if reservedSeq != 100 {
		t.Fatalf("reserved_seq = %d, want 100 (one segment)", reservedSeq)
	}

	// 读路径：maxSeq / unreadCount / 末条都必须基于已写水位。
	seqState := func(f *testing.T) *msg.ConversationSeqState {
		f.Helper()
		out, err := logic.NewGetConversationsSeqStateLogic(ctx, svcCtx).GetConversationsSeqState(&msg.GetConversationsSeqStateRequest{
			UserId:          receiver,
			ConversationIds: []string{conversationID},
		})
		if err != nil {
			f.Fatalf("GetConversationsSeqState: %v", err)
		}
		if len(out.States) != 1 {
			f.Fatalf("states = %d, want 1", len(out.States))
		}
		return out.States[0]
	}
	st := seqState(t)
	if st.MaxSeq != total {
		t.Fatalf("seq state MaxSeq = %d, want %d (reserved headroom must not leak into reads)", st.MaxSeq, total)
	}
	if st.UnreadCount != total {
		t.Fatalf("seq state UnreadCount = %d, want %d (segments must not inflate unread)", st.UnreadCount, total)
	}
	tailInternalID := results[len(results)-1].Row.MessageId
	var tailPublicID string
	if err := conn.QueryRowCtx(ctx, &tailPublicID, `select public_id from messages where message_id = $1`, tailInternalID); err != nil {
		t.Fatalf("read tail public_id: %v", err)
	}
	if st.LastMessage == nil || st.LastMessage.ServerMsgId != tailPublicID {
		t.Fatalf("seq state LastMessage = %+v, want the batch tail public id %s", st.LastMessage, tailPublicID)
	}

	// markRead 的上界是 max_seq：预留上界 100 必须被拒绝。
	if _, err := logic.NewMarkConversationAsReadLogic(ctx, svcCtx).MarkConversationAsRead(&msg.MarkConversationAsReadRequest{
		UserId:         receiver,
		ConversationId: conversationID,
		HasReadSeq:     reservedSeq,
	}); err == nil {
		t.Fatalf("MarkConversationAsRead(has_read_seq=%d) must be rejected: the upper bound is max_seq=%d", reservedSeq, total)
	}

	mark, err := logic.NewMarkConversationAsReadLogic(ctx, svcCtx).MarkConversationAsRead(&msg.MarkConversationAsReadRequest{
		UserId:         receiver,
		ConversationId: conversationID,
		HasReadSeq:     total,
	})
	if err != nil {
		t.Fatalf("MarkConversationAsRead(max_seq): %v", err)
	}
	if !mark.Updated || mark.UnreadCount != 0 || mark.MaxSeq != total {
		t.Fatalf("after mark read: updated=%v unread=%d max=%d, want true/0/%d", mark.Updated, mark.UnreadCount, mark.MaxSeq, total)
	}
	if st := seqState(t); st.UnreadCount != 0 || st.HasReadSeq != total {
		t.Fatalf("after mark read: unread=%d has_read=%d, want 0/%d", st.UnreadCount, st.HasReadSeq, total)
	}
}
