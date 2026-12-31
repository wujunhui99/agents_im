package logic

import (
	"context"
	"time"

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
	// Same-owner Agent siblings and org auto-connected Agents are automatically
	// accepted contacts even when no friendship row exists (or an old row was
	// deleted). Both are derived, never materialized.
	siblings, err := ownedSiblingAgentIDs(l.ctx, l.svcCtx, userID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	orgConnected, err := orgAutoConnectedAgentIDs(l.ctx, l.svcCtx, userID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	derived := append([]string{}, siblings...)
	derived = append(derived, orgConnected...)
	if len(derived) > 0 {
		accepted := make(map[string]bool, len(rows))
		for _, row := range rows {
			if row.Status == model.FriendshipStatusAccepted {
				accepted[row.FriendAccountId] = true
			}
		}
		displayIDs := append([]string{userID}, derived...)
		publicUsers, err := accountPublicIDs(l.ctx, l.svcCtx, displayIDs)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		for _, siblingID := range derived {
			if siblingID == userID || accepted[siblingID] {
				continue
			}
			accepted[siblingID] = true
			items = append(items, friendshipView(
				userID,
				siblingID,
				publicIDOrInternal(publicUsers, userID),
				publicIDOrInternal(publicUsers, siblingID),
				model.FriendshipStatusAccepted,
				time.Time{},
				time.Time{},
			))
		}
	}
	return &friends.ListFriendsResponse{Friends: items}, nil
}
