package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
)

// Friendship is the public projection of one directed friendship view.
type Friendship struct {
	UserID    string `json:"user_id"`
	FriendID  string `json:"friend_id"`
	Status    string `json:"status"`
	IsFriend  bool   `json:"is_friend"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// FriendshipBackend exposes the friendship status and deletion capabilities
// already offered by the web contacts API.
type FriendshipBackend interface {
	GetFriendship(ctx context.Context, userID, friendID string) (*Friendship, error)
	DeleteFriend(ctx context.Context, userID, friendID string) (*Friendship, bool, error)
}

func (b *RPCBackend) GetFriendship(ctx context.Context, userID, friendID string) (*Friendship, error) {
	if b.friends == nil {
		return nil, apperror.Internal("friend backend is not configured")
	}
	resp, err := b.friends.GetFriendship(ctx, &friendsclient.GetFriendshipRequest{UserId: userID, FriendId: friendID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	friend, ok := friendshipFromPB(resp.GetFriendship())
	if !ok {
		return nil, apperror.Internal("friendship public projection is unavailable")
	}
	return friend, nil
}

func (b *RPCBackend) DeleteFriend(ctx context.Context, userID, friendID string) (*Friendship, bool, error) {
	if b.friends == nil {
		return nil, false, apperror.Internal("friend backend is not configured")
	}
	resp, err := b.friends.DeleteFriend(ctx, &friendsclient.DeleteFriendRequest{UserId: userID, FriendId: friendID})
	if err != nil {
		return nil, false, rpcerror.FromStatus(err)
	}
	friend, ok := friendshipFromPB(resp.GetFriendship())
	if !ok {
		return nil, false, apperror.Internal("friendship public projection is unavailable")
	}
	return friend, resp.GetDeleted(), nil
}

func friendshipFromPB(item *friendsclient.Friendship) (*Friendship, bool) {
	if item == nil {
		return nil, false
	}
	userID := publicOrInternal(item.GetPublicUserId(), item.GetUserId())
	friendID := publicOrInternal(item.GetPublicFriendId(), item.GetFriendId())
	if !IsAccountPublicID(userID) || !IsAccountPublicID(friendID) {
		return nil, false
	}
	return &Friendship{
		UserID:    userID,
		FriendID:  friendID,
		Status:    item.GetStatus(),
		IsFriend:  item.GetIsFriend(),
		CreatedAt: item.GetCreatedAt(),
		UpdatedAt: item.GetUpdatedAt(),
	}, true
}
