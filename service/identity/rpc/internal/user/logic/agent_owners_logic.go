package logic

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
)

const defaultAgentOwnerFreeQuota = 3

// ListOwnedAgents returns every Agent identity owned by ownerRef (internal id or
// hum_ public id) together with the configured free quota.
func ListOwnedAgents(ctx context.Context, svcCtx *svc.ServiceContext, ownerRef string) (*agentownersv1.ListOwnedAgentsResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	ownerRef = strings.TrimSpace(ownerRef)
	if ownerRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("owner_user_id is required"))
	}
	ownerID, ownerPublicID, err := svcCtx.AgentOwners.FindOwnerAccount(ctx, ownerRef)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("owner account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	agents, err := svcCtx.AgentOwners.ListOwnedAgents(ctx, ownerID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	used, err := svcCtx.AgentOwners.CountOwnedAgents(ctx, ownerID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &agentownersv1.ListOwnedAgentsResponse{
		Agents:      ownedAgentsPB(agents, ""),
		OwnerUserId: ownerPublicID,
		QuotaLimit:  int32(agentOwnerQuota(svcCtx)),
		QuotaUsed:   int32(used),
	}, nil
}

// ListMyAgents resolves the calling Agent's explicit owner and returns all
// Agent identities owned by that human (including self). Ownerless/standalone
// Agents return only themselves with an empty owner and quotas.
func ListMyAgents(ctx context.Context, svcCtx *svc.ServiceContext, agentRef string) (*agentownersv1.ListMyAgentsResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	agentRef = strings.TrimSpace(agentRef)
	if agentRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("agent_id is required"))
	}
	record, err := svcCtx.AgentOwners.FindAgentOwner(ctx, agentRef)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("agent account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if record.OwnerAccountID == "" {
		profile, err := svcCtx.AgentOwners.FindAgentProfile(ctx, record.AgentAccountID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return nil, rpcerror.ToStatus(apperror.NotFound("agent account not found"))
			}
			return nil, rpcerror.ToStatus(err)
		}
		return &agentownersv1.ListMyAgentsResponse{
			Agents: ownedAgentsPB([]*model.OwnedAgentProfile{profile}, record.AgentAccountID),
		}, nil
	}
	agents, err := svcCtx.AgentOwners.ListOwnedAgents(ctx, record.OwnerAccountID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	used, err := svcCtx.AgentOwners.CountOwnedAgents(ctx, record.OwnerAccountID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &agentownersv1.ListMyAgentsResponse{
		Agents:      ownedAgentsPB(agents, record.AgentAccountID),
		OwnerUserId: record.OwnerPublicID,
		QuotaLimit:  int32(agentOwnerQuota(svcCtx)),
		QuotaUsed:   int32(used),
	}, nil
}

// RenameOwnedAgent changes the display name of an Agent owned by ownerRef.
// Non-owners (and unknown agents) get NOT_FOUND so ownership cannot be probed.
func RenameOwnedAgent(ctx context.Context, svcCtx *svc.ServiceContext, ownerRef, agentRef, displayName string) (*agentownersv1.OwnedAgentResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	ownerRef = strings.TrimSpace(ownerRef)
	agentRef = strings.TrimSpace(agentRef)
	displayName = strings.TrimSpace(displayName)
	if ownerRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("owner_user_id is required"))
	}
	if agentRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgumentField("agent_id is required", "agent_id"))
	}
	if displayName == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgumentField("display_name cannot be empty", "display_name"))
	}
	if len([]rune(displayName)) > 64 {
		return nil, rpcerror.ToStatus(apperror.InvalidArgumentField("display_name must be 64 characters or fewer", "display_name"))
	}
	ownerID, _, err := svcCtx.AgentOwners.FindOwnerAccount(ctx, ownerRef)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("owner account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	existing, err := svcCtx.AgentOwners.FindOwnedAgent(ctx, ownerID, agentRef)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("owned agent not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if err := svcCtx.AgentOwners.RenameOwnedAgent(ctx, ownerID, existing.AccountID, displayName); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("owned agent not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	updated, err := svcCtx.AgentOwners.FindOwnedAgent(ctx, ownerID, existing.AccountID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &agentownersv1.OwnedAgentResponse{Agent: ownedAgentPB(updated, existing.AccountID)}, nil
}

func agentOwnerQuota(svcCtx *svc.ServiceContext) int {
	if svcCtx != nil && svcCtx.AgentOwnerFreeQuota > 0 {
		return svcCtx.AgentOwnerFreeQuota
	}
	return defaultAgentOwnerFreeQuota
}

func ownedAgentsPB(agents []*model.OwnedAgentProfile, selfAccountID string) []*agentownersv1.OwnedAgent {
	out := make([]*agentownersv1.OwnedAgent, 0, len(agents))
	for _, agent := range agents {
		if agent == nil {
			continue
		}
		out = append(out, ownedAgentPB(agent, selfAccountID))
	}
	return out
}

func ownedAgentPB(agent *model.OwnedAgentProfile, selfAccountID string) *agentownersv1.OwnedAgent {
	relation := ""
	if strings.TrimSpace(selfAccountID) != "" {
		if agent.AccountID == selfAccountID {
			relation = "self"
		} else {
			relation = "sibling"
		}
	}
	capabilities := agent.Capabilities
	if capabilities == nil {
		capabilities = []string{}
	}
	return &agentownersv1.OwnedAgent{
		AgentId:      agent.PublicID,
		DisplayName:  agent.DisplayName,
		Name:         agent.Name,
		Description:  agent.Description,
		Capabilities: capabilities,
		Model:        agent.Model,
		CreatedAt:    formatRFC3339(agent.CreatedAt),
		UpdatedAt:    formatRFC3339(agent.UpdatedAt),
		Relation:     relation,
	}
}

func formatRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
