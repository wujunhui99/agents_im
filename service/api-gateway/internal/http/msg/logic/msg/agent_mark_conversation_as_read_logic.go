package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// AgentMarkConversationAsReadLogic serves
// POST /agent/conversations/:conversation_id/read for the authenticated human's
// paired Agent.
type AgentMarkConversationAsReadLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentMarkConversationAsReadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentMarkConversationAsReadLogic {
	return &AgentMarkConversationAsReadLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AgentMarkConversationAsReadLogic) MarkConversationAsRead(req *types.MarkConversationAsReadReq) (resp *types.MarkConversationAsReadResp, err error) {
	agent, err := resolvePairedAgent(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if err := validateAgentConversationID(req.ConversationID, agent); err != nil {
		return nil, err
	}
	return markConversationAsReadForUser(l.ctx, l.svcCtx, agent.GetUserId(), req)
}
