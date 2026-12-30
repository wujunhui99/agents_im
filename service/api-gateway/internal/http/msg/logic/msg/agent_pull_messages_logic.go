package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// AgentPullMessagesLogic serves GET /agent/conversations/:conversation_id/messages
// for the authenticated human's paired Agent.
type AgentPullMessagesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentPullMessagesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentPullMessagesLogic {
	return &AgentPullMessagesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AgentPullMessagesLogic) PullMessages(req *types.PullMessagesReq) (resp *types.PullMessagesResp, err error) {
	agent, err := resolvePairedAgent(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if err := validateAgentConversationID(req.ConversationID, agent); err != nil {
		return nil, err
	}
	return pullMessagesForUser(l.ctx, l.svcCtx, agent.GetUserId(), req)
}
