package msg

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/core/logx"
)

type PairedAgentSummary struct {
	AgentID     string `json:"agent_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

type PairedAgentData struct {
	Agent *PairedAgentSummary `json:"agent"`
}

type PairedAgentResp struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    PairedAgentData `json:"data"`
}

type PairedAgentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairedAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairedAgentLogic {
	return &PairedAgentLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetPairedAgent returns the same-email paired Agent of the authenticated human,
// or agent:null when the human has no pairing. Agent tokens are rejected and no
// Agent is ever auto-created.
func (l *PairedAgentLogic) GetPairedAgent() (*PairedAgentResp, error) {
	agent, err := lookupPairedAgent(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	var data PairedAgentData
	if agent != nil {
		data.Agent = &PairedAgentSummary{
			AgentID:     pairedAgentPublicID(agent),
			Email:       strings.TrimSpace(agent.GetEmail()),
			DisplayName: agent.GetDisplayName(),
		}
	}
	return &PairedAgentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    data,
	}, nil
}

func pairedAgentPublicID(agent *userpb.UserEntity) string {
	if id := strings.TrimSpace(agent.GetPublicUserId()); id != "" {
		return id
	}
	return strings.TrimSpace(agent.GetUserId())
}
