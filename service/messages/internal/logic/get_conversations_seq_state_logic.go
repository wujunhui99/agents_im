package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/query"
	grpcapi "github.com/wujunhui99/agents_im/service/messages/internal/interfaces/grpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetConversationsSeqStateLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetConversationsSeqStateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetConversationsSeqStateLogic {
	return &GetConversationsSeqStateLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// GetConversationsSeqState 返回会话 max/has_read/unread/末条（重连同步主接口；旧名 GetConversationSeqs）。
// 访问过滤与全量修复都在 application/query 里，本层只做 proto 映射。
func (l *GetConversationsSeqStateLogic) GetConversationsSeqState(in *msg.GetConversationsSeqStateRequest) (*msg.GetConversationsSeqStateResponse, error) {
	userID, err := resolveAccountRef(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	conversationIDs := make([]string, 0, len(in.GetConversationIds()))
	for _, ref := range in.GetConversationIds() {
		normalized, err := normalizeConversationRef(l.ctx, l.svcCtx, ref)
		if err != nil {
			return nil, grpcapi.MapError(err)
		}
		conversationIDs = append(conversationIDs, normalized)
	}
	result, err := l.svcCtx.App().ConversationSeqs.Handle(l.ctx, query.ConversationSeqsQuery{
		UserID:          userID,
		ConversationIDs: conversationIDs,
	})
	if err != nil {
		return nil, grpcapi.MapError(err)
	}

	if l.svcCtx.PublicMap != nil {
		l.svcCtx.PublicMap.EnrichStates(l.ctx, result.States)
	}
	out := make([]*msg.ConversationSeqState, 0, len(result.States))
	for _, state := range result.States {
		out = append(out, domainStateToPB(state))
	}
	return &msg.GetConversationsSeqStateResponse{States: out}, nil
}
