package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// AgentGetConversationSeqsLogic serves GET /agent/conversations/seqs for the
// authenticated human's paired Agent.
type AgentGetConversationSeqsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentGetConversationSeqsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentGetConversationSeqsLogic {
	return &AgentGetConversationSeqsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AgentGetConversationSeqsLogic) GetConversationSeqs(req *types.ConversationSeqsReq) (resp *types.ConversationSeqsResp, err error) {
	agent, err := resolvePairedAgent(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	for _, conversationID := range splitCommaQuery(req.ConversationIDs) {
		if err := validateAgentConversationID(conversationID, agent); err != nil {
			return nil, err
		}
	}
	return getConversationSeqsForUser(l.ctx, l.svcCtx, agent.GetUserId(), req)
}
