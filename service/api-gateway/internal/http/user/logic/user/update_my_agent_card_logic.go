package user

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateMyAgentCardLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateMyAgentCardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateMyAgentCardLogic {
	return &UpdateMyAgentCardLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// UpdateMyAgentCard replaces an owned Agent's card fields and owner-controlled
// visibility. Ownership is enforced by identity-rpc (non-owned -> NOT_FOUND).
func (l *UpdateMyAgentCardLogic) UpdateMyAgentCard(req *types.UpdateMyAgentCardReq) (*types.OwnedAgentResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		return nil, apperror.InvalidArgumentField("agent_id is required", "agent_id")
	}
	if l.svcCtx == nil || l.svcCtx.AgentOwners == nil {
		return nil, apperror.Internal("agent ownership backend is not configured")
	}
	displayName := req.DisplayName
	description := req.Description
	model := req.Model
	avatarMediaID := req.AvatarMediaID
	visibility := req.Visibility
	capabilities := append([]string(nil), req.Capabilities...)
	var email *string
	if value := strings.TrimSpace(req.Email); value != "" {
		email = &value
	}
	result, err := l.svcCtx.AgentOwners.UpdateOwnedAgent(l.ctx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId:   userID,
		AgentId:       agentID,
		DisplayName:   &displayName,
		Description:   &description,
		Capabilities:  &agentownersv1.CapabilitiesUpdate{Values: capabilities},
		Model:         &model,
		AvatarMediaId: &avatarMediaID,
		Visibility:    &visibility,
		Email:         email,
	})
	if err != nil {
		return nil, apiError(err)
	}
	agent, ok := ownedAgentFromPB(result.GetAgent())
	if !ok {
		return nil, apperror.Internal("agent ownership backend returned no agent")
	}
	return &types.OwnedAgentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.OwnedAgentData{Agent: agent},
	}, nil
}
