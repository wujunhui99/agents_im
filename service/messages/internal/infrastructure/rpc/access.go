// Package rpc adapts the msg context's cross-context clients (social: friends /
// groups) to the application/domain ports.
package rpc

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"
)

// Access implements port.ConversationAccessChecker:
//
//   - single chat: the caller must be one of the two participants (pure domain
//     rule, no downstream call);
//   - group chat: the social context's groups-rpc ListMembers is the authority
//     (one-way leaf call, messages → social);
//   - any other conversation id is opaque here (no participant rule applies).
type Access struct {
	groups groupsrpc.GroupMemberLister
}

// NewAccess builds the access adapter. A nil lister keeps the historical
// fail-loud behaviour for group conversations.
func NewAccess(groups groupsrpc.GroupMemberLister) *Access {
	return &Access{groups: groups}
}

// EnsureReadable authorises the caller's read access.
func (a *Access) EnsureReadable(ctx context.Context, userID string, conversationID domainmodel.ConversationID) error {
	if userA, userB, ok := conversationID.SingleParticipants(); ok {
		if userID != userA && userID != userB {
			return domainerrors.Forbidden("caller is not a conversation participant")
		}
		return nil
	}
	groupID, ok := conversationID.GroupID()
	if !ok {
		return nil
	}
	if a == nil || a.groups == nil {
		return domainerrors.Internal("group membership validator is not configured")
	}
	_, err := a.groups.ListMembers(ctx, groupsrpc.ListMembersRequest{
		GroupID:         groupID,
		RequesterUserID: userID,
	})
	if err != nil {
		return errormap.FromAppError(err)
	}
	return nil
}
