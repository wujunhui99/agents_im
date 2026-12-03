package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListFriendsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListFriendsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListFriendsLogic {
	return &ListFriendsLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// ListFriends 列出某用户的 accepted 好友。跨域好友资料由 api(BFF) 补全。
func (l *ListFriendsLogic) ListFriends(in *friends.ListFriendsRequest) (*friends.ListFriendsResponse, error) {
	userID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetUserId(), "user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	rows, err := l.svcCtx.FriendshipModel.ListByAccountStatus(l.ctx, userID, model.FriendshipStatusAccepted)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	items, err := friendshipsFromRows(l.ctx, l.svcCtx, rows)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &friends.ListFriendsResponse{Friends: items}, nil
}
