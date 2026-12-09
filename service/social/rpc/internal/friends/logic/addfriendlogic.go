package logic

import (
	"context"
	"errors"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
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

	// 限流：同一账号每滚动小时最多发起 N 次好友请求（默认 20），防止 Agent/脚本
	// 批量扫用户目录。计数含已存在关系的 created_at 重置，重复骚扰同一人也计入。
	limit := l.svcCtx.Config.FriendRequestLimitPerHour
	if limit <= 0 {
		limit = 20
	}
	recent, err := l.svcCtx.FriendshipModel.CountCreatedSince(l.ctx, userID, time.Now().Add(-time.Hour))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if recent >= int64(limit) {
		return nil, rpcerror.ToStatus(apperror.RateLimited("friend request rate limit exceeded"))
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
		if reverseErr == nil && reverse.Status == model.FriendshipStatusPending {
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
