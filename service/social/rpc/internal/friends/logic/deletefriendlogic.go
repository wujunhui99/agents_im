package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type DeleteFriendLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewDeleteFriendLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteFriendLogic {
	return &DeleteFriendLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// DeleteFriend 删除好友：双向把 accepted 关系置为 deleted；无 accepted 关系返回 NotFound。
func (l *DeleteFriendLogic) DeleteFriend(in *friends.DeleteFriendRequest) (*friends.DeleteFriendResponse, error) {
	userID, friendID, err := resolveFriendshipPair(l.ctx, l.svcCtx, in.GetUserId(), in.GetFriendId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// Same-owner Agent siblings are automatically friends and cannot be
	// unfriended; deleting the stored row would not change the derived relation.
	sameOwner, err := areSameOwnerAgents(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if sameOwner {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("same-owner agent relationship is automatic and cannot be removed"))
	}
	orgConnected, err := areOrgAutoConnectedAgents(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if orgConnected {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("organization auto-connect agent relationship is automatic and cannot be removed"))
	}

	var row *model.Friendships
	err = l.svcCtx.FriendshipModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		m := l.svcCtx.FriendshipModel.WithSession(session)
		deleted, err := m.MarkAcceptedDeleted(ctx, userID, friendID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return apperror.NotFound("friendship not found")
			}
			return err
		}
		if err := m.MarkAcceptedDeletedSilent(ctx, friendID, userID); err != nil {
			return err
		}
		row = deleted
		return nil
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	friendship, err := toFriendship(l.ctx, l.svcCtx, row)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &friends.DeleteFriendResponse{Friendship: friendship, Deleted: true}, nil
}
