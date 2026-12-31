package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/query"
	grpcapi "github.com/wujunhui99/agents_im/service/messages/internal/interfaces/grpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PullMessagesLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewPullMessagesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PullMessagesLogic {
	return &PullMessagesLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// PullMessages 按用户视角拉历史（Redis 优先留待 Phase 2；Phase 1 走 PG，行为对齐旧实现）。
// 校验、访问控制与可见边界都在 application/query 里；本层只做 proto 映射和附件 URL 签发。
func (l *PullMessagesLogic) PullMessages(in *msg.PullMessagesRequest) (*msg.PullMessagesResponse, error) {
	userID, err := resolveAccountRef(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	conversationID, err := normalizeConversationRef(l.ctx, l.svcCtx, in.GetConversationId())
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	result, err := l.svcCtx.App().ListMessages.Handle(l.ctx, query.ListMessagesQuery{
		UserID:         userID,
		ConversationID: conversationID,
		FromSeq:        in.GetFromSeq(),
		ToSeq:          in.GetToSeq(),
		Limit:          int(in.GetLimit()),
		Order:          in.GetOrder(),
	})
	if err != nil {
		return nil, grpcapi.MapError(err)
	}

	if l.svcCtx.PublicMap != nil {
		l.svcCtx.PublicMap.Enrich(l.ctx, result.Messages...)
	}
	out := make([]*msg.Message, 0, len(result.Messages))
	for _, message := range result.Messages {
		out = append(out, domainMessageToPB(message))
	}
	// 附件 URL 由属主域一次签齐（短 TTL presigned GET，客户端直连 RustFS）。
	attachMediaURLs(l.ctx, l.svcCtx.MediaURLs, result.Messages, out)
	return &msg.PullMessagesResponse{
		Messages: out,
		IsEnd:    result.IsEnd,
		NextSeq:  result.NextSeq.Int64(),
	}, nil
}
