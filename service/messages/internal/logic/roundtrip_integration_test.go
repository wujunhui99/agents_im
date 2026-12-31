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

	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/messages/internal/logic"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 读路径 roundtrip：写路径已改为同步持久化 + 进程内投递（target-architecture-v2
// §5）；写路径的 seq/幂等/背压由 send_message_logic_test.go 覆盖，这里按同一事务
// 形状直接用 goctl model 播种，再验证拉历史 → seq 状态 → 已读。
func TestSingleTextReadPathRoundtrip(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for messages integration tests")
	}

	conn := postgres.New(dsn)
	svcCtx := &svc.ServiceContext{
		Messages: model.NewMessagesModel(conn),
		Threads:  model.NewConversationThreadsModel(conn),
		States:   model.NewUserConversationStatesModel(conn),
	}

	ctx := context.Background()
	uniq := time.Now().UnixNano()
	sender := fmt.Sprintf("msgit-sender-%d", uniq)
	receiver := fmt.Sprintf("msgit-receiver-%d", uniq)
	convID := model.SingleConversationID(sender, receiver)
	// message_id 自 #531 起为雪花 bigint；这里用 uniq(纳秒) 作合法 bigint，wire 仍十进制串。
	serverMsgIDInt := uniq

	// 播种一条 seq=1 的单聊消息（事务形状对齐 SendMessage 的同步写事务）。
	err := svcCtx.Messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		msgs := svcCtx.Messages.WithSession(session)
		threads := svcCtx.Threads.WithSession(session)
		states := svcCtx.States.WithSession(session)

		nextSeq, err := threads.AllocateSeqRange(ctx, convID, model.UpsertConversationParams{
			ChatType:    model.ChatTypeSingle,
			SingleUserA: sender,
			SingleUserB: receiver,
		}, 1)
		if err != nil {
			return err
		}
		sendTime := time.Now().UTC()
		contentJSON, err := model.EncodeMessageContent("text", "hello messages read path")
		if err != nil {
			return err
		}
		inserted, err := msgs.InsertReturning(ctx, &model.Messages{
			MessageId:         serverMsgIDInt,
			ClientMsgId:       fmt.Sprintf("msgit-cmid-%d", uniq),
			SenderAccountId:   sender,
			ConversationId:    convID,
			Seq:               nextSeq,
			ConversationType:  1,
			ReceiverAccountId: receiver,
			ContentType:       1,
			Content:           contentJSON,
			MessageOrigin:     1,
			PayloadHash:       fmt.Sprintf("msgit-hash-%d", uniq),
			ClientSendTime:    sql.NullTime{Time: sendTime, Valid: true},
		})
		if err != nil {
			return err
		}
		if err := states.UpsertVisible(ctx, []string{sender, receiver}, convID, 0); err != nil {
			return err
		}
		if err := states.UpsertSenderRead(ctx, sender, convID, nextSeq); err != nil {
			return err
		}
		return threads.UpdateAfterMessage(ctx, convID, strconv.FormatInt(inserted.MessageId, 10), nextSeq, sendTime)
	})
	if err != nil {
		t.Fatalf("seed message: %v", err)
	}

	// 1) 接收方拉历史可见该消息
	pull, err := logic.NewPullMessagesLogic(ctx, svcCtx).PullMessages(&msg.PullMessagesRequest{
		UserId:         receiver,
		ConversationId: convID,
	})
	if err != nil {
		t.Fatalf("PullMessages: %v", err)
	}
	if len(pull.Messages) != 1 || pull.Messages[0].Seq != 1 {
		t.Fatalf("expected 1 pulled message seq=1, got %+v", pull.Messages)
	}
	// The API field is the external msg_... id; the internal snowflake id must not
	// be rendered, and the public field must agree with it.
	if !publicid.IsPublicID(pull.Messages[0].ServerMsgId) {
		t.Fatalf("pulled server_msg_id = %q, want a msg_ public id", pull.Messages[0].ServerMsgId)
	}
	if pull.Messages[0].PublicServerMsgId != pull.Messages[0].ServerMsgId {
		t.Fatalf("public_server_msg_id = %q, server_msg_id = %q", pull.Messages[0].PublicServerMsgId, pull.Messages[0].ServerMsgId)
	}
	var persistedPublicID string
	if err := conn.QueryRowCtx(ctx, &persistedPublicID, `select public_id from messages where message_id = $1`, serverMsgIDInt); err != nil {
		t.Fatalf("read persisted public_id: %v", err)
	}
	if persistedPublicID != pull.Messages[0].ServerMsgId {
		t.Fatalf("persisted public_id = %q, pulled = %q", persistedPublicID, pull.Messages[0].ServerMsgId)
	}

	// 2) 接收方 seq 状态：max=1、未读=1
	seqState := func(user string) *msg.ConversationSeqState {
		out, err := logic.NewGetConversationsSeqStateLogic(ctx, svcCtx).GetConversationsSeqState(&msg.GetConversationsSeqStateRequest{
			UserId:          user,
			ConversationIds: []string{convID},
		})
		if err != nil {
			t.Fatalf("GetConversationsSeqState(%s): %v", user, err)
		}
		if len(out.States) != 1 {
			t.Fatalf("expected 1 state for %s, got %d", user, len(out.States))
		}
		return out.States[0]
	}
	st := seqState(receiver)
	if st.MaxSeq != 1 || st.UnreadCount != 1 {
		t.Fatalf("receiver before read: expected max=1 unread=1, got max=%d unread=%d", st.MaxSeq, st.UnreadCount)
	}

	// 3) 接收方已读到 seq=1 → 未读归零
	mark, err := logic.NewMarkConversationAsReadLogic(ctx, svcCtx).MarkConversationAsRead(&msg.MarkConversationAsReadRequest{
		UserId:         receiver,
		ConversationId: convID,
		HasReadSeq:     1,
	})
	if err != nil {
		t.Fatalf("MarkConversationAsRead: %v", err)
	}
	if !mark.Updated || mark.UnreadCount != 0 {
		t.Fatalf("expected updated=true unread=0, got updated=%v unread=%d", mark.Updated, mark.UnreadCount)
	}
	if st := seqState(receiver); st.UnreadCount != 0 || st.HasReadSeq != 1 {
		t.Fatalf("receiver after read: expected unread=0 has_read=1, got unread=%d has_read=%d", st.UnreadCount, st.HasReadSeq)
	}
}
