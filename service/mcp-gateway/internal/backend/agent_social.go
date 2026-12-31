package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
)

// AgentCard is the public Agent Card projection (issue #738).
type AgentCard struct {
	AgentID       string   `json:"agent_id"`
	OwnerUserID   string   `json:"owner_user_id,omitempty"`
	DisplayName   string   `json:"display_name,omitempty"`
	Name          string   `json:"name,omitempty"`
	Email         string   `json:"email,omitempty"`
	Description   string   `json:"description,omitempty"`
	Capabilities  []string `json:"capabilities"`
	Model         string   `json:"model,omitempty"`
	AvatarMediaID string   `json:"avatar_media_id,omitempty"`
	AvatarURL     string   `json:"avatar_url,omitempty"`
	Visibility    string   `json:"visibility,omitempty"`
	CreatedAt     string   `json:"created_at,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// AgentCardPatch is a partial self-service card update.
type AgentCardPatch struct {
	DisplayName   *string
	Description   *string
	Capabilities  *[]string
	Model         *string
	AvatarMediaID *string
	Email         *string
}

// OrgAgent is one org-visible Agent together with the orgs it is visible in.
type OrgAgent struct {
	Card   AgentCard `json:"card"`
	OrgIDs []string  `json:"org_ids"`
}

// AgentCardBackend exposes visibility-enforced card reads, self card edits and
// org Agent discovery to the MCP tools.
type AgentCardBackend interface {
	GetAgentCard(ctx context.Context, viewerID, targetID string) (*AgentCard, error)
	UpdateMyAgentCard(ctx context.Context, agentID string, patch AgentCardPatch) (*AgentCard, error)
	ListOrgAgents(ctx context.Context, callerAgentID string) ([]OrgAgent, error)
}

// WithAgentSocial attaches the local social-rpc AgentSocial client.
func (b *RPCBackend) WithAgentSocial(client agentsocialv1.AgentSocialClient) *RPCBackend {
	b.agentSocial = client
	return b
}

func agentCardFromPB(item *agentownersv1.AgentCard) (*AgentCard, bool) {
	if item == nil || !IsAccountPublicID(item.GetAgentId()) {
		return nil, false
	}
	capabilities := append([]string(nil), item.GetCapabilities()...)
	if capabilities == nil {
		capabilities = []string{}
	}
	return &AgentCard{
		AgentID:       item.GetAgentId(),
		OwnerUserID:   item.GetOwnerUserId(),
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

// GetAgentCard enforces visibility through social-rpc CanViewAgentCard before
// exposing the raw identity card. Unrelated/non-visible Agents map to NOT_FOUND
// so the tool cannot be used as an existence oracle.
func (b *RPCBackend) GetAgentCard(ctx context.Context, viewerID, targetID string) (*AgentCard, error) {
	if b.agentSocial == nil || b.agentOwners == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	decision, err := b.agentSocial.CanViewAgentCard(ctx, &agentsocialv1.CanViewAgentCardRequest{
		ViewerAccountId: viewerID,
		TargetAgentId:   targetID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	if !decision.GetAllowed() {
		return nil, apperror.NotFound("agent not found")
	}
	resp, err := b.agentOwners.GetAgentCards(ctx, &agentownersv1.GetAgentCardsRequest{AgentIds: []string{targetID}})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	for _, item := range resp.GetAgents() {
		if card, ok := agentCardFromPB(item); ok && card.AgentID == targetID {
			return card, nil
		}
	}
	return nil, apperror.NotFound("agent not found")
}

// UpdateMyAgentCard edits the authenticated Agent's own card fields.
func (b *RPCBackend) UpdateMyAgentCard(ctx context.Context, agentID string, patch AgentCardPatch) (*AgentCard, error) {
	if b.agentOwners == nil {
		return nil, apperror.Internal("agent ownership backend is not configured")
	}
	req := &agentownersv1.UpdateMyAgentCardRequest{
		AgentId:       agentID,
		DisplayName:   patch.DisplayName,
		Description:   patch.Description,
		Model:         patch.Model,
		AvatarMediaId: patch.AvatarMediaID,
		Email:         patch.Email,
	}
	if patch.Capabilities != nil {
		req.Capabilities = &agentownersv1.CapabilitiesUpdate{Values: *patch.Capabilities}
	}
	resp, err := b.agentOwners.UpdateMyAgentCard(ctx, req)
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	card, ok := agentCardFromPB(resp.GetAgent())
	if !ok {
		return nil, apperror.Internal("agent card projection is unavailable")
	}
	return card, nil
}

// ListOrgAgents discovers org-visible Agents in the calling Agent's orgs and
// hydrates their cards from identity-rpc.
func (b *RPCBackend) ListOrgAgents(ctx context.Context, callerAgentID string) ([]OrgAgent, error) {
	if b.agentSocial == nil || b.agentOwners == nil {
		return nil, apperror.Internal("agent social backend is not configured")
	}
	resp, err := b.agentSocial.ListDiscoverableAgents(ctx, &agentsocialv1.ListDiscoverableAgentsRequest{CallerAgentId: callerAgentID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	ids := make([]string, 0, len(resp.GetAgents()))
	orgIDs := make(map[string][]string, len(resp.GetAgents()))
	for _, item := range resp.GetAgents() {
		if item == nil || !IsAccountPublicID(item.GetAgentId()) {
			continue
		}
		ids = append(ids, item.GetAgentId())
		orgIDs[item.GetAgentId()] = append([]string(nil), item.GetOrgIds()...)
	}
	if len(ids) == 0 {
		return []OrgAgent{}, nil
	}
	cardsResp, err := b.agentOwners.GetAgentCards(ctx, &agentownersv1.GetAgentCardsRequest{AgentIds: ids})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	cards := make(map[string]*AgentCard, len(cardsResp.GetAgents()))
	for _, item := range cardsResp.GetAgents() {
		if card, ok := agentCardFromPB(item); ok {
			cards[card.AgentID] = card
		}
	}
	out := make([]OrgAgent, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		card := cards[id]
		if card == nil {
			card = &AgentCard{AgentID: id, Capabilities: []string{}}
		}
		list := orgIDs[id]
		if list == nil {
			list = []string{}
		}
		out = append(out, OrgAgent{Card: *card, OrgIDs: list})
	}
	return out, nil
}
