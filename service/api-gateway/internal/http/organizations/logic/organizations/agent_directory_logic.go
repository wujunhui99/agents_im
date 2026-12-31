package organizations

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/zeromicro/go-zero/core/logx"
)

type ListOrganizationAgentsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListOrganizationAgentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListOrganizationAgentsLogic {
	return &ListOrganizationAgentsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *ListOrganizationAgentsLogic) ListOrganizationAgents(req *types.ListOrganizationAgentsReq) (*types.ListOrganizationAgentsResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx == nil || l.svcCtx.AgentSocial == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	resp, err := l.svcCtx.AgentSocial.ListOrganizationAgents(l.ctx, &agentsocialv1.ListOrganizationAgentsRequest{
		OrgId:              req.OrgID,
		RequesterAccountId: accountID,
		Limit:              req.Limit,
		Offset:             req.Offset,
	})
	if err != nil {
		return nil, apiError(err)
	}
	ids := make([]string, 0, len(resp.GetAgents()))
	for _, item := range resp.GetAgents() {
		if item != nil && strings.TrimSpace(item.GetAgentId()) != "" {
			ids = append(ids, item.GetAgentId())
		}
	}
	cards := map[string]*agentownersv1.AgentCard{}
	if len(ids) > 0 {
		if l.svcCtx.AgentOwners == nil {
			return nil, apperror.Internal("agent ownership backend is not configured")
		}
		cardResp, err := l.svcCtx.AgentOwners.GetAgentCards(l.ctx, &agentownersv1.GetAgentCardsRequest{AgentIds: ids})
		if err != nil {
			return nil, apiError(err)
		}
		for _, card := range cardResp.GetAgents() {
			if card != nil && card.GetAgentId() != "" {
				cards[card.GetAgentId()] = card
			}
		}
	}
	agents := make([]types.OrganizationAgent, 0, len(resp.GetAgents()))
	for _, item := range resp.GetAgents() {
		if item == nil {
			continue
		}
		agent := types.OrganizationAgent{
			AgentID:        item.GetAgentId(),
			OwnerAccountID: item.GetOwnerAccountId(),
			Capabilities:   []string{},
		}
		if card := cards[item.GetAgentId()]; card != nil {
			agent.DisplayName = card.GetDisplayName()
			agent.Name = card.GetName()
			agent.Email = card.GetEmail()
			agent.Description = card.GetDescription()
			capabilities := append([]string(nil), card.GetCapabilities()...)
			if capabilities == nil {
				capabilities = []string{}
			}
			agent.Capabilities = capabilities
			agent.Model = card.GetModel()
			agent.AvatarMediaID = card.GetAvatarMediaId()
			agent.AvatarURL = card.GetAvatarUrl()
		}
		agents = append(agents, agent)
	}
	return &types.ListOrganizationAgentsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ListOrganizationAgentsData{
			OrgID:  resp.GetOrgId(),
			Agents: agents,
			Total:  resp.GetTotal(),
			Limit:  resp.GetLimit(),
			Offset: resp.GetOffset(),
		},
	}, nil
}

func policyFromRPC(policy *agentsocialv1.OrganizationAgentPolicy) types.OrganizationAgentPolicy {
	if policy == nil {
		return types.OrganizationAgentPolicy{}
	}
	return types.OrganizationAgentPolicy{
		OrgID:                   policy.GetOrgId(),
		AgentDirectoryEnabled:   policy.GetAgentDirectoryEnabled(),
		AgentAutoConnectEnabled: policy.GetAgentAutoConnectEnabled(),
		CurrentUserRole:         policy.GetCurrentUserRole(),
	}
}

type GetOrganizationAgentPolicyLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetOrganizationAgentPolicyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetOrganizationAgentPolicyLogic {
	return &GetOrganizationAgentPolicyLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *GetOrganizationAgentPolicyLogic) GetOrganizationAgentPolicy(req *types.GetOrganizationAgentPolicyReq) (*types.OrganizationAgentPolicyResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx == nil || l.svcCtx.AgentSocial == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	resp, err := l.svcCtx.AgentSocial.GetOrganizationAgentPolicy(l.ctx, &agentsocialv1.GetOrganizationAgentPolicyRequest{
		OrgId:              req.OrgID,
		RequesterAccountId: accountID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.OrganizationAgentPolicyResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.OrganizationAgentPolicyData{Policy: policyFromRPC(resp.GetPolicy())},
	}, nil
}

type UpdateOrganizationAgentPolicyLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateOrganizationAgentPolicyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateOrganizationAgentPolicyLogic {
	return &UpdateOrganizationAgentPolicyLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *UpdateOrganizationAgentPolicyLogic) UpdateOrganizationAgentPolicy(req *types.UpdateOrganizationAgentPolicyReq) (*types.OrganizationAgentPolicyResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx == nil || l.svcCtx.AgentSocial == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	resp, err := l.svcCtx.AgentSocial.UpdateOrganizationAgentPolicy(l.ctx, &agentsocialv1.UpdateOrganizationAgentPolicyRequest{
		OrgId:                   req.OrgID,
		OperatorAccountId:       accountID,
		AgentDirectoryEnabled:   req.AgentDirectoryEnabled,
		AgentAutoConnectEnabled: req.AgentAutoConnectEnabled,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.OrganizationAgentPolicyResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.OrganizationAgentPolicyData{Policy: policyFromRPC(resp.GetPolicy())},
	}, nil
}
