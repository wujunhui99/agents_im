package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
)

// FriendRequest is one pending friendship row projected to public ids.
type FriendRequest struct {
	UserID   string `json:"user_id"`
	FriendID string `json:"friend_id"`
	Status   string `json:"status"`
}

// CreateGroupInput is the normalized create_temp_group RPC input.
type CreateGroupInput struct {
	CreatorUserID string
	Name          string
	Description   string
	MemberUserIDs []string
}

// SocialWriter extends Backend with friend and group write operations.
// RPCBackend implements these methods; the tools call them through Backend
// once the interface is extended (see patch_backend_interface.py).
type SocialWriter interface {
	AddFriend(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	ListFriendRequests(ctx context.Context, userID string) (incoming, outgoing []FriendRequest, err error)
	AcceptFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	RejectFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error)
	CreateGroup(ctx context.Context, in CreateGroupInput) (*Group, error)
	JoinGroup(ctx context.Context, userID, groupID string) (*GroupMember, error)
}

// AddFriend creates a pending friend request (or accepts a reverse pending one).
func (b *RPCBackend) AddFriend(ctx context.Context, userID, friendID string) (*FriendRequest, error) {
	resp, err := b.friends.AddFriend(ctx, &friendsclient.AddFriendRequest{
		UserId:   userID,
		FriendId: friendID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return friendRequestFromPB(resp.GetFriendship()), nil
}

// ListFriendRequests lists pending incoming and outgoing friend requests.
func (b *RPCBackend) ListFriendRequests(ctx context.Context, userID string) ([]FriendRequest, []FriendRequest, error) {
	resp, err := b.friends.ListFriendRequests(ctx, &friendsclient.ListFriendRequestsRequest{UserId: userID})
	if err != nil {
		return nil, nil, rpcerror.FromStatus(err)
	}
	incoming := make([]FriendRequest, 0, len(resp.GetIncoming()))
	for _, item := range resp.GetIncoming() {
		if fr := friendRequestFromPB(item); fr != nil {
			incoming = append(incoming, *fr)
		}
	}
	outgoing := make([]FriendRequest, 0, len(resp.GetOutgoing()))
	for _, item := range resp.GetOutgoing() {
		if fr := friendRequestFromPB(item); fr != nil {
			outgoing = append(outgoing, *fr)
		}
	}
	return incoming, outgoing, nil
}

// AcceptFriendRequest accepts an incoming friend request.
func (b *RPCBackend) AcceptFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error) {
	resp, err := b.friends.AcceptFriendRequest(ctx, &friendsclient.FriendRequestDecisionRequest{
		UserId:   userID,
		FriendId: friendID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return friendRequestFromPB(resp.GetFriendship()), nil
}

// RejectFriendRequest rejects an incoming friend request.
func (b *RPCBackend) RejectFriendRequest(ctx context.Context, userID, friendID string) (*FriendRequest, error) {
	resp, err := b.friends.RejectFriendRequest(ctx, &friendsclient.FriendRequestDecisionRequest{
		UserId:   userID,
		FriendId: friendID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return friendRequestFromPB(resp.GetFriendship()), nil
}

// CreateGroup creates a group owned by the authenticated agent.
func (b *RPCBackend) CreateGroup(ctx context.Context, in CreateGroupInput) (*Group, error) {
	resp, err := b.groups.CreateGroup(ctx, &groupsclient.CreateGroupRequest{
		CreatorUserId: in.CreatorUserID,
		Name:          in.Name,
		Description:   in.Description,
		MemberUserIds: in.MemberUserIDs,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return groupFromPB(resp.GetGroup()), nil
}

// JoinGroup adds the authenticated agent to an existing group.
func (b *RPCBackend) JoinGroup(ctx context.Context, userID, groupID string) (*GroupMember, error) {
	resp, err := b.groups.JoinGroup(ctx, &groupsclient.JoinGroupRequest{
		GroupId: groupID,
		UserId:  userID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	return groupMemberFromPB(resp.GetMember()), nil
}

func friendRequestFromPB(item *friendsclient.Friendship) *FriendRequest {
	if item == nil {
		return nil
	}
	userID := item.GetPublicUserId()
	friendID := item.GetPublicFriendId()
	if !IsAccountPublicID(userID) || !IsAccountPublicID(friendID) {
		return nil
	}
	return &FriendRequest{
		UserID:   userID,
		FriendID: friendID,
		Status:   item.GetStatus(),
	}
}

func groupFromPB(item *groupsclient.Group) *Group {
	if item == nil {
		return nil
	}
	groupID := item.GetPublicGroupId()
	if !IsGroupPublicID(groupID) {
		return nil
	}
	return &Group{
		GroupID:         groupID,
		Name:            item.GetName(),
		Description:     item.GetDescription(),
		Announcement:    item.GetAnnouncement(),
		AvatarURL:       item.GetAvatarUrl(),
		CurrentUserRole: item.GetCurrentUserRole(),
		OrgID:           item.GetPublicOrgId(),
		CreatedAt:       item.GetCreatedAt(),
		UpdatedAt:       item.GetUpdatedAt(),
	}
}

func groupMemberFromPB(item *groupsclient.GroupMember) *GroupMember {
	if item == nil {
		return nil
	}
	userID := item.GetPublicUserId()
	if userID == "" {
		userID = item.GetUserId()
	}
	if !IsAccountPublicID(userID) {
		return nil
	}
	return &GroupMember{
		UserID:   userID,
		Role:     item.GetRole(),
		State:    item.GetState(),
		JoinedAt: item.GetJoinedAt(),
	}
}
