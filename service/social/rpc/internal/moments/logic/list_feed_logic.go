package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListFeedLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListFeedLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListFeedLogic {
	return &ListFeedLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// ListFeed 返回本人 + accepted 好友的动态（按时间倒序，keyset 分页）。
// 好友的 private 动态不会进入结果；本人的 private 动态会出现在自己的流里。
func (l *ListFeedLogic) ListFeed(in *momentspb.ListFeedRequest) (*momentspb.ListFeedResponse, error) {
	viewer, err := viewerID(in.GetViewerId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	cursor, err := decodeFeedCursor(in.GetCursor())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	friends, err := friendIDs(l.ctx, l.svcCtx, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	limit := clampFeedLimit(in.GetLimit())
	rows, err := l.svcCtx.MomentModel.ListFeed(l.ctx, viewer, friends, cursor, limit+1)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	views, err := loadMomentViews(l.ctx, l.svcCtx, rows, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	nextCursor := ""
	if hasMore && len(rows) > 0 {
		nextCursor = encodeFeedCursor(rows[len(rows)-1])
	}
	return &momentspb.ListFeedResponse{Moments: views, NextCursor: nextCursor, HasMore: hasMore}, nil
}
