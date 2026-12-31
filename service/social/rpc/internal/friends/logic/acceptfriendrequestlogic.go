package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AcceptFriendRequestLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewAcceptFriendRequestLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AcceptFriendRequestLogic {
	return &AcceptFriendRequestLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// AcceptFriendRequest 接受好友请求：user_id 接受来自 friend_id 的待定请求，双向置 accepted。
func (l *AcceptFriendRequestLogic) AcceptFriendRequest(in *friends.FriendRequestDecisionRequest) (*friends.FriendRequestDecisionResponse, error) {
	userID, requesterID, err := resolveFriendshipPair(l.ctx, l.svcCtx, in.GetUserId(), in.GetFriendId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	ownerApproval, err := requiresOwnerApproval(l.ctx, l.svcCtx, requesterID, userID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if ownerApproval {
		return nil, rpcerror.ToStatus(apperror.Forbidden("cross-owner agent friend request requires approval by the target agent's human owner"))
	}
	row, err := decideFriendRequest(l.ctx, l.svcCtx.FriendshipModel, userID, requesterID, model.FriendshipStatusAccepted)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	friendship, err := toFriendship(l.ctx, l.svcCtx, row)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &friends.FriendRequestDecisionResponse{Friendship: friendship, Updated: true}, nil
}
