package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/command"
	grpcapi "github.com/wujunhui99/agents_im/service/msg/rpc/internal/interfaces/grpc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/svc"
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
	result, err := l.svcCtx.App().MarkRead.Handle(l.ctx, command.MarkRead{
		UserID:         in.GetUserId(),
		ConversationID: in.GetConversationId(),
		HasReadSeq:     in.GetHasReadSeq(),
	})
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	return &msg.MarkConversationAsReadResponse{
		ConversationId: result.State.ConversationID.String(),
		HasReadSeq:     result.State.HasReadSeq.Int64(),
		MaxSeq:         result.State.MaxSeq.Int64(),
		UnreadCount:    result.State.UnreadCount,
		Updated:        result.Updated,
	}, nil
}
