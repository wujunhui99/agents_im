// Code scaffolded by goctl. Safe to edit.

package moments

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListMomentsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListMomentsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMomentsLogic {
	return &ListMomentsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// ListMoments 返回本人 + 好友的动态流（时间倒序，keyset 分页）。
func (l *ListMomentsLogic) ListMoments(req *types.ListMomentsReq) (*types.ListMomentsResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.MomentsRPC.ListFeed(l.ctx, &momentspb.ListFeedRequest{
		ViewerId: viewer,
		Cursor:   req.Cursor,
		Limit:    req.Limit,
	})
	if err != nil {
		return nil, apiError(err)
	}
	h, err := hydrateMoments(l.ctx, l.svcCtx, result.GetMoments())
	if err != nil {
		return nil, err
	}
	items := make([]types.Moment, 0, len(result.GetMoments()))
	for _, item := range result.GetMoments() {
		items = append(items, momentFromRPC(item, viewer, h))
	}
	return &types.ListMomentsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ListMomentsData{
			Moments:    items,
			NextCursor: result.GetNextCursor(),
			HasMore:    result.GetHasMore(),
		},
	}, nil
}
