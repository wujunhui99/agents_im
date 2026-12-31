package logic

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
)

// areSameOwnerAgents reports whether two accounts are distinct Agent identities
// owned by the same human. A nil Ownership directory (unit tests without
// ownership) disables the derived relation.
func areSameOwnerAgents(ctx context.Context, svcCtx *svc.ServiceContext, userRef, friendRef string) (bool, error) {
	if svcCtx == nil || svcCtx.Ownership == nil {
		return false, nil
	}
	return svcCtx.Ownership.AgentsShareOwner(ctx, userRef, friendRef)
}

// ownedSiblingAgentIDs returns the internal account ids of the other Agents
// owned by the same human as userRef.
func ownedSiblingAgentIDs(ctx context.Context, svcCtx *svc.ServiceContext, userRef string) ([]string, error) {
	if svcCtx == nil || svcCtx.Ownership == nil {
		return nil, nil
	}
	return svcCtx.Ownership.OwnedSiblingAgents(ctx, userRef)
}

func areOrgAutoConnectedAgents(ctx context.Context, svcCtx *svc.ServiceContext, userRef, friendRef string) (bool, error) {
	if svcCtx == nil || svcCtx.Ownership == nil {
		return false, nil
	}
	return svcCtx.Ownership.AreOrgAutoConnectedAgents(ctx, userRef, friendRef)
}

func orgAutoConnectedAgentIDs(ctx context.Context, svcCtx *svc.ServiceContext, userRef string) ([]string, error) {
	if svcCtx == nil || svcCtx.Ownership == nil {
		return nil, nil
	}
	return svcCtx.Ownership.OrgAutoConnectedAgentIDs(ctx, userRef)
}

func requiresOwnerApproval(ctx context.Context, svcCtx *svc.ServiceContext, requesterRef, targetRef string) (bool, error) {
	if svcCtx == nil || svcCtx.Ownership == nil {
		return false, nil
	}
	return svcCtx.Ownership.RequiresOwnerApproval(ctx, requesterRef, targetRef)
}

// siblingFriendshipView builds the derived accepted friendship between two
// same-owner Agents. Existing row timestamps are reused when present.
func siblingFriendshipView(ctx context.Context, svcCtx *svc.ServiceContext, userID, friendID string, existing *model.Friendships) (*friends.Friendship, error) {
	publicUsers, err := accountPublicIDs(ctx, svcCtx, []string{userID, friendID})
	if err != nil {
		return nil, err
	}
	var createdAt, updatedAt time.Time
	if existing != nil {
		createdAt = existing.CreatedAt
		updatedAt = existing.UpdatedAt
	}
	return friendshipView(
		userID,
		friendID,
		publicIDOrInternal(publicUsers, userID),
		publicIDOrInternal(publicUsers, friendID),
		model.FriendshipStatusAccepted,
		createdAt,
		updatedAt,
	), nil
}
