package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type AddFriendLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewAddFriendLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AddFriendLogic {
	return &AddFriendLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// AddFriend 发起好友请求：双方互发即互相成为好友（pending -> accepted），否则落 pending。
func (l *AddFriendLogic) AddFriend(in *friends.AddFriendRequest) (*friends.AddFriendResponse, error) {
	userID, friendID, err := resolveFriendshipPair(l.ctx, l.svcCtx, in.GetUserId(), in.GetFriendId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// Same-owner Agent siblings are already accepted friends: adding one is
	// an idempotent no-op that returns the accepted relation, never a request.
	sameOwner, err := areSameOwnerAgents(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if sameOwner {
		var existing *model.Friendships
		if row, rowErr := l.svcCtx.FriendshipModel.FindOneByAccountIdFriendAccountId(l.ctx, userID, friendID); rowErr == nil {
			existing = row
		} else if !errors.Is(rowErr, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(rowErr)
		}
		friendship, err := siblingFriendshipView(l.ctx, l.svcCtx, userID, friendID, existing)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		return &friends.AddFriendResponse{Friendship: friendship, Created: false}, nil
	}
	orgConnected, err := areOrgAutoConnectedAgents(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if orgConnected {
		var existing *model.Friendships
		if row, rowErr := l.svcCtx.FriendshipModel.FindOneByAccountIdFriendAccountId(l.ctx, userID, friendID); rowErr == nil {
			existing = row
		} else if !errors.Is(rowErr, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(rowErr)
		}
		friendship, err := siblingFriendshipView(l.ctx, l.svcCtx, userID, friendID, existing)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		return &friends.AddFriendResponse{Friendship: friendship, Created: false}, nil
	}

	ownerApprovalRequired, err := requiresOwnerApproval(l.ctx, l.svcCtx, userID, friendID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	var row *model.Friendships
	created := true
	err = l.svcCtx.FriendshipModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		m := l.svcCtx.FriendshipModel.WithSession(session)

		existing, err := m.FindPairForUpdate(ctx, userID, friendID)
		if err == nil && (existing.Status == model.FriendshipStatusAccepted || existing.Status == model.FriendshipStatusPending) {
			row = existing
			created = false
			return nil
		}
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return err
		}

		reverse, reverseErr := m.FindPairForUpdate(ctx, friendID, userID)
		if reverseErr != nil && !errors.Is(reverseErr, model.ErrNotFound) {
			return reverseErr
		}
		if !ownerApprovalRequired && reverseErr == nil && reverse.Status == model.FriendshipStatusPending {
			accepted, err := m.UpsertStatus(ctx, userID, friendID, model.FriendshipStatusAccepted)
			if err != nil {
				return err
			}
			if _, err := m.UpsertStatus(ctx, friendID, userID, model.FriendshipStatusAccepted); err != nil {
				return err
			}
			row = accepted
			return nil
		}

		pending, err := m.UpsertStatus(ctx, userID, friendID, model.FriendshipStatusPending)
		if err != nil {
			return err
		}
		row = pending
		return nil
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	friendship, err := toFriendship(l.ctx, l.svcCtx, row)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &friends.AddFriendResponse{Friendship: friendship, Created: created}, nil
}
