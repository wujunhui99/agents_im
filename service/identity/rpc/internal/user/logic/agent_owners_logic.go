package logic

import (
	"context"
	"errors"
	"fmt"
	stdmail "net/mail"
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
	limit, err := effectiveAgentOwnerQuota(ctx, svcCtx, ownerID)
	if err != nil {
		return nil, err
	}
	return &agentownersv1.ListOwnedAgentsResponse{
		Agents:      ownedAgentsPB(agents, ""),
		OwnerUserId: ownerPublicID,
		QuotaLimit:  int32(limit),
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
	limit, err := effectiveAgentOwnerQuota(ctx, svcCtx, record.OwnerAccountID)
	if err != nil {
		return nil, err
	}
	return &agentownersv1.ListMyAgentsResponse{
		Agents:      ownedAgentsPB(agents, record.AgentAccountID),
		OwnerUserId: record.OwnerPublicID,
		QuotaLimit:  int32(limit),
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

const (
	maxAgentDescriptionRunes = 500
	maxAgentCapabilities     = 20
	maxAgentCapabilityRunes  = 64
	maxAgentModelRunes       = 80
	agentVisibilityOwnerOnly = "owner_only"
	agentVisibilityOrg       = "organization"
)

// cardPatchInput carries the optional fields of an Agent Card update.
type cardPatchInput struct {
	displayName  *string
	description  *string
	model        *string
	avatar       *string
	visibility   *string
	capabilities *[]string
	email        *string
}

// UpdateOwnedAgent edits an owned Agent's card (and owner-controlled visibility).
func UpdateOwnedAgent(ctx context.Context, svcCtx *svc.ServiceContext, in *agentownersv1.UpdateOwnedAgentRequest) (*agentownersv1.OwnedAgentResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	ownerRef := strings.TrimSpace(in.GetOwnerUserId())
	agentRef := strings.TrimSpace(in.GetAgentId())
	if ownerRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("owner_user_id is required"))
	}
	if agentRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgumentField("agent_id is required", "agent_id"))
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
	input := cardInputFromUpdateOwned(in)
	patch, err := buildAgentCardPatch(ctx, svcCtx, existing.AccountID, existing.Email, input)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if err := svcCtx.AgentOwners.UpdateAgentCard(ctx, existing.AccountID, ownerID, patch); err != nil {
		if errors.Is(err, model.ErrEmailAlreadySet) {
			return nil, rpcerror.ToStatus(apperror.AlreadyExists("agent email is already set and cannot be changed"))
		}
		if model.IsUniqueViolation(err) {
			return nil, rpcerror.ToStatus(apperror.AlreadyExists("email already exists"))
		}
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("owned agent not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	updated, err := svcCtx.AgentOwners.FindOwnedAgent(ctx, ownerID, existing.AccountID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &agentownersv1.OwnedAgentResponse{Agent: ownedAgentPB(updated, "")}, nil
}

// UpdateMyAgentCard lets an Agent edit its own card fields (never visibility).
func UpdateMyAgentCard(ctx context.Context, svcCtx *svc.ServiceContext, in *agentownersv1.UpdateMyAgentCardRequest) (*agentownersv1.AgentCardResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	agentRef := strings.TrimSpace(in.GetAgentId())
	if agentRef == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgumentField("agent_id is required", "agent_id"))
	}
	profile, err := svcCtx.AgentOwners.FindAgentProfile(ctx, agentRef)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("agent account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	input := cardInputFromUpdateMy(in)
	patch, err := buildAgentCardPatch(ctx, svcCtx, profile.AccountID, profile.Email, input)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if err := svcCtx.AgentOwners.UpdateAgentCard(ctx, profile.AccountID, "", patch); err != nil {
		if errors.Is(err, model.ErrEmailAlreadySet) {
			return nil, rpcerror.ToStatus(apperror.AlreadyExists("agent email is already set and cannot be changed"))
		}
		if model.IsUniqueViolation(err) {
			return nil, rpcerror.ToStatus(apperror.AlreadyExists("email already exists"))
		}
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("agent account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	updated, err := svcCtx.AgentOwners.FindAgentProfile(ctx, profile.AccountID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &agentownersv1.AgentCardResponse{Agent: agentCardPB(updated)}, nil
}

// GetAgentCards returns raw Agent cards by public/internal id. Visibility is
// enforced by the caller (BFF / MCP gateway) before exposing a card.
func GetAgentCards(ctx context.Context, svcCtx *svc.ServiceContext, agentIDs []string) (*agentownersv1.GetAgentCardsResponse, error) {
	if svcCtx == nil || svcCtx.AgentOwners == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("agent ownership model is not configured"))
	}
	refs := make([]string, 0, len(agentIDs))
	for _, id := range agentIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			refs = append(refs, trimmed)
		}
	}
	if len(refs) == 0 {
		return &agentownersv1.GetAgentCardsResponse{Agents: []*agentownersv1.AgentCard{}}, nil
	}
	profiles, err := svcCtx.AgentOwners.GetAgentCards(ctx, refs)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	cards := make([]*agentownersv1.AgentCard, 0, len(profiles))
	for _, profile := range profiles {
		if profile != nil {
			cards = append(cards, agentCardPB(profile))
		}
	}
	return &agentownersv1.GetAgentCardsResponse{Agents: cards}, nil
}

func cardInputFromUpdateOwned(in *agentownersv1.UpdateOwnedAgentRequest) cardPatchInput {
	var capabilities *[]string
	if in.Capabilities != nil {
		values := append([]string(nil), in.Capabilities.GetValues()...)
		capabilities = &values
	}
	return cardPatchInput{
		displayName:  in.DisplayName,
		description:  in.Description,
		model:        in.Model,
		avatar:       in.AvatarMediaId,
		visibility:   in.Visibility,
		capabilities: capabilities,
		email:        in.Email,
	}
}

func cardInputFromUpdateMy(in *agentownersv1.UpdateMyAgentCardRequest) cardPatchInput {
	var capabilities *[]string
	if in.Capabilities != nil {
		values := append([]string(nil), in.Capabilities.GetValues()...)
		capabilities = &values
	}
	return cardPatchInput{
		displayName:  in.DisplayName,
		description:  in.Description,
		model:        in.Model,
		avatar:       in.AvatarMediaId,
		capabilities: capabilities,
		email:        in.Email,
	}
}

func normalizeAgentEmail(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", apperror.InvalidArgumentField("email is required", "email")
	}
	address, err := stdmail.ParseAddress(value)
	if err != nil || strings.TrimSpace(address.Address) == "" {
		return "", apperror.InvalidArgumentField("email is invalid", "email")
	}
	normalized := strings.ToLower(strings.TrimSpace(address.Address))
	if !strings.Contains(normalized, "@") || len(normalized) > 254 {
		return "", apperror.InvalidArgumentField("email is invalid", "email")
	}
	return normalized, nil
}

func buildAgentCardPatch(ctx context.Context, svcCtx *svc.ServiceContext, agentAccountID, existingEmail string, in cardPatchInput) (model.AgentCardPatch, error) {
	if in.displayName == nil && in.description == nil && in.model == nil &&
		in.avatar == nil && in.visibility == nil && in.capabilities == nil && in.email == nil {
		return model.AgentCardPatch{}, apperror.InvalidArgument("at least one card field is required")
	}
	patch := model.AgentCardPatch{}
	emailChanged := false
	if in.email != nil {
		raw := strings.TrimSpace(*in.email)
		existing := strings.ToLower(strings.TrimSpace(existingEmail))
		if raw == "" {
			if existing != "" {
				return model.AgentCardPatch{}, apperror.InvalidArgumentField("agent email cannot be cleared once set", "email")
			}
		} else {
			normalized, err := normalizeAgentEmail(raw)
			if err != nil {
				return model.AgentCardPatch{}, err
			}
			if existing != "" {
				if existing != normalized {
					return model.AgentCardPatch{}, apperror.AlreadyExists("agent email is already set and cannot be changed")
				}
			} else {
				patch.Email = &normalized
				emailChanged = true
			}
		}
	}
	if !emailChanged && in.displayName == nil && in.description == nil && in.model == nil &&
		in.avatar == nil && in.visibility == nil && in.capabilities == nil {
		return model.AgentCardPatch{}, apperror.InvalidArgument("at least one card field is required")
	}
	if in.displayName != nil {
		value := strings.TrimSpace(*in.displayName)
		if value == "" {
			return model.AgentCardPatch{}, apperror.InvalidArgumentField("display_name cannot be empty", "display_name")
		}
		if len([]rune(value)) > 64 {
			return model.AgentCardPatch{}, apperror.InvalidArgumentField("display_name must be 64 characters or fewer", "display_name")
		}
		patch.DisplayName = &value
	}
	if in.description != nil {
		value := strings.TrimSpace(*in.description)
		if len([]rune(value)) > maxAgentDescriptionRunes {
			return model.AgentCardPatch{}, apperror.InvalidArgumentField(
				fmt.Sprintf("description must be %d characters or fewer", maxAgentDescriptionRunes), "description")
		}
		patch.Description = &value
	}
	if in.model != nil {
		value := strings.TrimSpace(*in.model)
		if len([]rune(value)) > maxAgentModelRunes {
			return model.AgentCardPatch{}, apperror.InvalidArgumentField(
				fmt.Sprintf("model must be %d characters or fewer", maxAgentModelRunes), "model")
		}
		patch.Model = &value
	}
	if in.capabilities != nil {
		values := make([]string, 0, len(*in.capabilities))
		seen := make(map[string]struct{}, len(*in.capabilities))
		for _, raw := range *in.capabilities {
			value := strings.TrimSpace(raw)
			if value == "" {
				return model.AgentCardPatch{}, apperror.InvalidArgumentField("capabilities must not contain empty values", "capabilities")
			}
			if len([]rune(value)) > maxAgentCapabilityRunes {
				return model.AgentCardPatch{}, apperror.InvalidArgumentField(
					fmt.Sprintf("each capability must be %d characters or fewer", maxAgentCapabilityRunes), "capabilities")
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			values = append(values, value)
			if len(values) > maxAgentCapabilities {
				return model.AgentCardPatch{}, apperror.InvalidArgumentField(
					fmt.Sprintf("capabilities must contain at most %d values", maxAgentCapabilities), "capabilities")
			}
		}
		patch.Capabilities = &values
	}
	if in.visibility != nil {
		value := strings.TrimSpace(*in.visibility)
		if value != agentVisibilityOwnerOnly && value != agentVisibilityOrg {
			return model.AgentCardPatch{}, apperror.InvalidArgumentField(
				"visibility must be owner_only or organization", "visibility")
		}
		patch.Visibility = &value
	}
	if in.avatar != nil {
		value := strings.TrimSpace(*in.avatar)
		if value == "" {
			zero := int64(0)
			empty := ""
			patch.AvatarMediaID = &zero
			patch.AvatarURL = &empty
		} else {
			mediaID, err := resolveMediaRef(ctx, svcCtx, value)
			if err != nil {
				return model.AgentCardPatch{}, err
			}
			if svcCtx == nil || svcCtx.AvatarValidator == nil {
				return model.AgentCardPatch{}, apperror.Internal("avatar validator is not configured")
			}
			if err := svcCtx.AvatarValidator.ValidateAvatarMedia(ctx, agentAccountID, mediaID); err != nil {
				return model.AgentCardPatch{}, err
			}
			parsed, err := model.ParseAvatarMediaID(mediaID)
			if err != nil {
				return model.AgentCardPatch{}, apperror.InvalidArgumentField("avatar_media_id must be a media id", "avatar_media_id")
			}
			urlValue := DurableAvatarURL(mediaID)
			patch.AvatarMediaID = &parsed
			patch.AvatarURL = &urlValue
		}
	}
	return patch, nil
}

func agentOwnerQuota(svcCtx *svc.ServiceContext) int {
	if svcCtx != nil && svcCtx.AgentOwnerFreeQuota > 0 {
		return svcCtx.AgentOwnerFreeQuota
	}
	return defaultAgentOwnerFreeQuota
}

// effectiveAgentOwnerQuota adds the owner's active paid Agent seats (within
// the entitlement time window) on top of the configured free quota.
func effectiveAgentOwnerQuota(ctx context.Context, svcCtx *svc.ServiceContext, ownerAccountID string) (int, error) {
	paid, err := svcCtx.AgentOwners.ActivePaidAgentSeats(ctx, ownerAccountID, time.Now().UTC())
	if err != nil {
		return 0, rpcerror.ToStatus(err)
	}
	if paid < 0 {
		paid = 0
	}
	return agentOwnerQuota(svcCtx) + paid, nil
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
		AgentId:       agent.PublicID,
		DisplayName:   agent.DisplayName,
		Name:          agent.Name,
		Email:         agent.Email,
		Description:   agent.Description,
		Capabilities:  capabilities,
		Model:         agent.Model,
		AvatarMediaId: agent.AvatarMediaID,
		AvatarUrl:     agent.AvatarURL,
		Visibility:    normalizedVisibility(agent.Visibility),
		CreatedAt:     formatRFC3339(agent.CreatedAt),
		UpdatedAt:     formatRFC3339(agent.UpdatedAt),
		Relation:      relation,
	}
}

func agentCardPB(agent *model.OwnedAgentProfile) *agentownersv1.AgentCard {
	if agent == nil {
		return nil
	}
	capabilities := agent.Capabilities
	if capabilities == nil {
		capabilities = []string{}
	}
	displayName := agent.DisplayName
	if displayName == "" {
		displayName = agent.Name
	}
	return &agentownersv1.AgentCard{
		AgentId:       agent.PublicID,
		OwnerUserId:   agent.OwnerPublicID,
		DisplayName:   displayName,
		Name:          agent.Name,
		Email:         agent.Email,
		Description:   agent.Description,
		Capabilities:  capabilities,
		Model:         agent.Model,
		AvatarMediaId: agent.AvatarMediaID,
		AvatarUrl:     agent.AvatarURL,
		Visibility:    normalizedVisibility(agent.Visibility),
		CreatedAt:     formatRFC3339(agent.CreatedAt),
		UpdatedAt:     formatRFC3339(agent.UpdatedAt),
	}
}

func normalizedVisibility(value string) string {
	if value == agentVisibilityOrg {
		return agentVisibilityOrg
	}
	return agentVisibilityOwnerOnly
}

func formatRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
