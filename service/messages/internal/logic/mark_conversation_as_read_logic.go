package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	grpcapi "github.com/wujunhui99/agents_im/service/messages/internal/interfaces/grpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type MarkConversationAsReadLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewMarkConversationAsReadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MarkConversationAsReadLogic {
	return &MarkConversationAsReadLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// MarkConversationAsRead 把整会话已读推进到 has_read_seq。
// 访问控制、seq 上界校验与 FOR UPDATE 事务都在 application/command 里；本层只做映射。
func (l *MarkConversationAsReadLogic) MarkConversationAsRead(in *msg.MarkConversationAsReadRequest) (*msg.MarkConversationAsReadResponse, error) {
	userID, err := resolveAccountRef(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	conversationID, err := normalizeConversationRef(l.ctx, l.svcCtx, in.GetConversationId())
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	result, err := l.svcCtx.App().MarkRead.Handle(l.ctx, command.MarkRead{
		UserID:         userID,
		ConversationID: conversationID,
		HasReadSeq:     in.GetHasReadSeq(),
	})
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	responseConversationID := result.State.ConversationID.String()
	if l.svcCtx.PublicMap != nil {
		responseConversationID = l.svcCtx.PublicMap.PublicConversationID(l.ctx, responseConversationID)
	}
	return &msg.MarkConversationAsReadResponse{
		ConversationId: responseConversationID,
		HasReadSeq:     result.State.HasReadSeq.Int64(),
		MaxSeq:         result.State.MaxSeq.Int64(),
		UnreadCount:    result.State.UnreadCount,
		Updated:        result.Updated,
	}, nil
}
