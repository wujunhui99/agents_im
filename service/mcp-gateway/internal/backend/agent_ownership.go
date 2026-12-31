package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
)

// OwnedAgent is the public projection of one Agent identity owned by the same
// human as the calling Agent.
type OwnedAgent struct {
	AgentID       string   `json:"agent_id"`
	DisplayName   string   `json:"display_name,omitempty"`
	Name          string   `json:"name,omitempty"`
	Email         string   `json:"email,omitempty"`
	Description   string   `json:"description,omitempty"`
	Capabilities  []string `json:"capabilities"`
	Model         string   `json:"model,omitempty"`
	AvatarMediaID string   `json:"avatar_media_id,omitempty"`
	AvatarURL     string   `json:"avatar_url,omitempty"`
	Visibility    string   `json:"visibility,omitempty"`
	Relation      string   `json:"relation"`
	CreatedAt     string   `json:"created_at,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// MyAgentsResult is the owner-scoped Agent list returned by list_my_agents.
type MyAgentsResult struct {
	OwnerUserID string
	QuotaUsed   int
	QuotaLimit  int
	Agents      []OwnedAgent
}

// OwnershipBackend resolves the explicit human -> Agent ownership relation.
type OwnershipBackend interface {
	ListMyAgents(ctx context.Context, agentID string) (*MyAgentsResult, error)
}

// WithAgentOwners attaches the identity-rpc AgentOwners client.
func (b *RPCBackend) WithAgentOwners(client agentownersv1.AgentOwnersClient) *RPCBackend {
	b.agentOwners = client
	return b
}

// ListMyAgents calls agentowners.v1.ListMyAgents for the authenticated Agent.
func (b *RPCBackend) ListMyAgents(ctx context.Context, agentID string) (*MyAgentsResult, error) {
	if b.agentOwners == nil {
		return nil, apperror.Internal("agent ownership backend is not configured")
	}
	resp, err := b.agentOwners.ListMyAgents(ctx, &agentownersv1.ListMyAgentsRequest{AgentId: agentID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	result := &MyAgentsResult{
		OwnerUserID: resp.GetOwnerUserId(),
		QuotaUsed:   int(resp.GetQuotaUsed()),
		QuotaLimit:  int(resp.GetQuotaLimit()),
		Agents:      make([]OwnedAgent, 0, len(resp.GetAgents())),
	}
	for _, agent := range resp.GetAgents() {
		if agent == nil || !IsAccountPublicID(agent.GetAgentId()) {
			continue
		}
		capabilities := append([]string(nil), agent.GetCapabilities()...)
		if capabilities == nil {
			capabilities = []string{}
		}
		result.Agents = append(result.Agents, OwnedAgent{
			AgentID:       agent.GetAgentId(),
			DisplayName:   agent.GetDisplayName(),
			Name:          agent.GetName(),
			Email:         agent.GetEmail(),
			Description:   agent.GetDescription(),
			Capabilities:  capabilities,
			Model:         agent.GetModel(),
			AvatarMediaID: agent.GetAvatarMediaId(),
			AvatarURL:     agent.GetAvatarUrl(),
			Visibility:    agent.GetVisibility(),
			Relation:      agent.GetRelation(),
			CreatedAt:     agent.GetCreatedAt(),
			UpdatedAt:     agent.GetUpdatedAt(),
		})
	}
	return result, nil
}
