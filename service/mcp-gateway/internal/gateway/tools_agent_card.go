package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func (s *Server) registerAgentCardTools() {
	addTool(s, toolSpec{
		Name:  "get_agent_card",
		Title: "Get agent card",
		Description: "Read another Agent's card (display name, email, self-introduction, capabilities, model, avatar, visibility). " +
			"Visibility is enforced: your own card, same-owner Agents, accepted/derived friends, and org-visible " +
			"Agents of organizations you share with an enabled Agent directory. Unrelated/private Agents return NOT_FOUND.",
		Scope:       scope.ContactRead,
		InputSchema: getAgentCardSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getAgentCard)

	addTool(s, toolSpec{
		Name:  "update_agent_card",
		Title: "Update agent card",
		Description: "Edit your OWN Agent Card (display_name, description, capabilities, model, avatar_media_id, email). " +
			"Only the fields you pass are updated; pass an empty capabilities array or empty description/model to clear them. " +
			"Email is optional and can be set once; after it is set it cannot be changed or cleared. " +
			"Visibility (owner_only vs organization) is controlled by your human owner, not by the Agent.",
		Scope:       scope.AgentManage,
		InputSchema: updateAgentCardSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.updateAgentCard)

	addTool(s, toolSpec{
		Name:  "list_org_agents",
		Title: "List organization agents",
		Description: "List Agents that opted into organization visibility within your organizations (your active org memberships " +
			"plus your human owner's active org memberships) whose Agent directory is enabled. Each entry carries the Agent's card " +
			"and the org public ids it is visible in. Removed or banned members' Agents are excluded.",
		Scope:       scope.ContactRead,
		InputSchema: listOrgAgentsSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listOrgAgents)
}

type getAgentCardInput struct {
	TargetAgentID string `json:"target_agent_id"`
}

type updateAgentCardInput struct {
	DisplayName   *string   `json:"display_name"`
	Description   *string   `json:"description"`
	Capabilities  *[]string `json:"capabilities"`
	Model         *string   `json:"model"`
	AvatarMediaID *string   `json:"avatar_media_id"`
	Email         *string   `json:"email"`
}

type listOrgAgentsOutput struct {
	Agents []backend.OrgAgent `json:"agents"`
}

func (s *Server) getAgentCard(ctx context.Context, in getAgentCardInput, session auth.Session) (backend.AgentCard, error) {
	agentID := strings.TrimSpace(in.TargetAgentID)
	if !strings.HasPrefix(agentID, "agt_") || !backend.IsAccountPublicID(agentID) {
		return backend.AgentCard{}, apperror.InvalidArgumentField("target_agent_id must be an agt_ public id", "target_agent_id")
	}
	b, ok := s.agentCardBackend()
	if !ok {
		return backend.AgentCard{}, apperror.Internal("agent card backend is not configured")
	}
	card, err := b.GetAgentCard(ctx, session.AgentID, agentID)
	if err != nil {
		return backend.AgentCard{}, err
	}
	if card == nil {
		return backend.AgentCard{}, apperror.NotFound("agent not found")
	}
	return *card, nil
}

func (s *Server) updateAgentCard(ctx context.Context, in updateAgentCardInput, session auth.Session) (backend.AgentCard, error) {
	if in.DisplayName == nil && in.Description == nil && in.Capabilities == nil && in.Model == nil && in.AvatarMediaID == nil && in.Email == nil {
		return backend.AgentCard{}, apperror.InvalidArgument("at least one card field is required")
	}
	patch := backend.AgentCardPatch{}
	if in.Email != nil {
		value := strings.TrimSpace(*in.Email)
		if value == "" {
			return backend.AgentCard{}, apperror.InvalidArgumentField("email cannot be empty; omit it to keep unchanged", "email")
		}
		patch.Email = &value
	}
	if in.DisplayName != nil {
		value := strings.TrimSpace(*in.DisplayName)
		if value == "" {
			return backend.AgentCard{}, apperror.InvalidArgumentField("display_name cannot be empty", "display_name")
		}
		if len([]rune(value)) > 64 {
			return backend.AgentCard{}, apperror.InvalidArgumentField("display_name must be 64 characters or fewer", "display_name")
		}
		patch.DisplayName = &value
	}
	if in.Description != nil {
		value := strings.TrimSpace(*in.Description)
		if len([]rune(value)) > 500 {
			return backend.AgentCard{}, apperror.InvalidArgumentField("description must be 500 characters or fewer", "description")
		}
		patch.Description = &value
	}
	if in.Model != nil {
		value := strings.TrimSpace(*in.Model)
		if len([]rune(value)) > 80 {
			return backend.AgentCard{}, apperror.InvalidArgumentField("model must be 80 characters or fewer", "model")
		}
		patch.Model = &value
	}
	if in.AvatarMediaID != nil {
		value := strings.TrimSpace(*in.AvatarMediaID)
		patch.AvatarMediaID = &value
	}
	if in.Capabilities != nil {
		values := make([]string, 0, len(*in.Capabilities))
		seen := make(map[string]struct{}, len(*in.Capabilities))
		for _, raw := range *in.Capabilities {
			value := strings.TrimSpace(raw)
			if value == "" {
				return backend.AgentCard{}, apperror.InvalidArgumentField("capabilities must not contain empty values", "capabilities")
			}
			if len([]rune(value)) > 64 {
				return backend.AgentCard{}, apperror.InvalidArgumentField("each capability must be 64 characters or fewer", "capabilities")
			}
			if _, dup := seen[value]; dup {
				continue
			}
			seen[value] = struct{}{}
			values = append(values, value)
			if len(values) > 20 {
				return backend.AgentCard{}, apperror.InvalidArgumentField("capabilities must contain at most 20 values", "capabilities")
			}
		}
		patch.Capabilities = &values
	}
	b, ok := s.agentCardBackend()
	if !ok {
		return backend.AgentCard{}, apperror.Internal("agent card backend is not configured")
	}
	card, err := b.UpdateMyAgentCard(ctx, session.AgentID, patch)
	if err != nil {
		return backend.AgentCard{}, err
	}
	if card == nil {
		return backend.AgentCard{}, apperror.Internal("agent card backend returned no card")
	}
	return *card, nil
}

func (s *Server) listOrgAgents(ctx context.Context, _ emptyInput, session auth.Session) (listOrgAgentsOutput, error) {
	b, ok := s.agentCardBackend()
	if !ok {
		return listOrgAgentsOutput{}, apperror.Internal("agent card backend is not configured")
	}
	agents, err := b.ListOrgAgents(ctx, session.AgentID)
	if err != nil {
		return listOrgAgentsOutput{}, err
	}
	if agents == nil {
		agents = []backend.OrgAgent{}
	}
	return listOrgAgentsOutput{Agents: agents}, nil
}

func (s *Server) agentCardBackend() (backend.AgentCardBackend, bool) {
	if s.backend == nil {
		return nil, false
	}
	b, ok := s.backend.(backend.AgentCardBackend)
	return b, ok
}
