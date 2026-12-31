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

type ListMyAgentsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListMyAgentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMyAgentsLogic {
	return &ListMyAgentsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// ListMyAgents returns the logged-in human's explicitly owned Agent identities
// and the current usage against the free quota.
func (l *ListMyAgentsLogic) ListMyAgents(_ *types.ListMyAgentsReq) (*types.ListMyAgentsResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx == nil || l.svcCtx.AgentOwners == nil {
		return nil, apperror.Internal("agent ownership backend is not configured")
	}
	result, err := l.svcCtx.AgentOwners.ListOwnedAgents(l.ctx, &agentownersv1.ListOwnedAgentsRequest{OwnerUserId: userID})
	if err != nil {
		return nil, apiError(err)
	}
	agents := make([]types.OwnedAgent, 0, len(result.GetAgents()))
	for _, item := range result.GetAgents() {
		if converted, ok := ownedAgentFromPB(item); ok {
			agents = append(agents, converted)
		}
	}
	used, limit := int(result.GetQuotaUsed()), int(result.GetQuotaLimit())
	if used < len(agents) {
		used = len(agents)
	}
	remaining := limit - used
	if remaining < 0 {
		remaining = 0
	}
	return &types.ListMyAgentsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ListMyAgentsData{
			Agents: agents,
			Quota: types.OwnedAgentsQuota{
				Used:      used,
				Limit:     limit,
				Remaining: remaining,
			},
		},
	}, nil
}

type RenameMyAgentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRenameMyAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RenameMyAgentLogic {
	return &RenameMyAgentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// RenameMyAgent updates an owned Agent's display name. Ownership is enforced by
// the identity service; non-owned ids map to NOT_FOUND.
func (l *RenameMyAgentLogic) RenameMyAgent(req *types.RenameMyAgentReq) (*types.OwnedAgentResp, error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		return nil, apperror.InvalidArgumentField("agent_id is required", "agent_id")
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		return nil, apperror.InvalidArgumentField("display_name cannot be empty", "display_name")
	}
	if l.svcCtx == nil || l.svcCtx.AgentOwners == nil {
		return nil, apperror.Internal("agent ownership backend is not configured")
	}
	result, err := l.svcCtx.AgentOwners.RenameOwnedAgent(l.ctx, &agentownersv1.RenameOwnedAgentRequest{
		OwnerUserId: userID,
		AgentId:     agentID,
		DisplayName: displayName,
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

func ownedAgentFromPB(item *agentownersv1.OwnedAgent) (types.OwnedAgent, bool) {
	if item == nil || strings.TrimSpace(item.GetAgentId()) == "" {
		return types.OwnedAgent{}, false
	}
	capabilities := append([]string(nil), item.GetCapabilities()...)
	if capabilities == nil {
		capabilities = []string{}
	}
	return types.OwnedAgent{
		AgentID:       item.GetAgentId(),
		DisplayName:   item.GetDisplayName(),
		Name:          item.GetName(),
		Email:         item.GetEmail(),
		Description:   item.GetDescription(),
		Capabilities:  capabilities,
		Model:         item.GetModel(),
		AvatarMediaID: item.GetAvatarMediaId(),
		AvatarURL:     item.GetAvatarUrl(),
		Visibility:    item.GetVisibility(),
		CreatedAt:     item.GetCreatedAt(),
		UpdatedAt:     item.GetUpdatedAt(),
	}, true
}
