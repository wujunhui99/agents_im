package logic

import (
	"context"
	"errors"
	"time"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetFriendshipLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetFriendshipLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetFriendshipLogic {
	return &GetFriendshipLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// GetFriendship 查询 user_id 视角下与 friend_id 的关系：命中正向行直接返回；
// 仅有反向 pending（对方发来未处理的请求）则合成一条 pending；都没有则返回 none。
func (l *GetFriendshipLogic) GetFriendship(in *friends.GetFriendshipRequest) (*friends.GetFriendshipResponse, error) {
	userID, friendID, err := resolveFriendshipPair(l.ctx, l.svcCtx, in.GetUserId(), in.GetFriendId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicUsers, err := accountPublicIDs(l.ctx, l.svcCtx, []string{userID, friendID})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicUserID := publicIDOrInternal(publicUsers, userID)
	publicFriendID := publicIDOrInternal(publicUsers, friendID)

	// Same-owner Agent siblings are always accepted friends, regardless of a
	// stored row (e.g. one deleted before ownership existed or materialized).
	sameOwner, err := areSameOwnerAgents(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if !sameOwner {
		sameOwner, err = areOrgAutoConnectedAgents(l.ctx, l.svcCtx, userID, friendID)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}
	if sameOwner {
		var existing *model.Friendships
		if row, rowErr := l.svcCtx.FriendshipModel.FindOneByAccountIdFriendAccountId(l.ctx, userID, friendID); rowErr == nil {
			existing = row
		} else if !errors.Is(rowErr, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(rowErr)
		}
		var createdAt, updatedAt time.Time
		if existing != nil {
			createdAt = existing.CreatedAt
			updatedAt = existing.UpdatedAt
		}
		view := friendshipView(userID, friendID, publicUserID, publicFriendID, model.FriendshipStatusAccepted, createdAt, updatedAt)
		return &friends.GetFriendshipResponse{Friendship: view}, nil
	}

	row, err := l.svcCtx.FriendshipModel.FindOneByAccountIdFriendAccountId(l.ctx, userID, friendID)
	if err == nil {
		return &friends.GetFriendshipResponse{Friendship: friendshipFromRow(row, publicUsers)}, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return nil, rpcerror.ToStatus(err)
	}

	reverse, reverseErr := l.svcCtx.FriendshipModel.FindOneByAccountIdFriendAccountId(l.ctx, friendID, userID)
	if reverseErr == nil && reverse.Status == model.FriendshipStatusPending {
		view := friendshipView(userID, friendID, publicUserID, publicFriendID, model.FriendshipStatusPending, reverse.CreatedAt, reverse.UpdatedAt)
		return &friends.GetFriendshipResponse{Friendship: view}, nil
	}
	if reverseErr != nil && !errors.Is(reverseErr, model.ErrNotFound) {
		return nil, rpcerror.ToStatus(reverseErr)
	}

	return &friends.GetFriendshipResponse{Friendship: noneFriendship(userID, friendID, publicUserID, publicFriendID)}, nil
}
