package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type LikeMomentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLikeMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LikeMomentLogic {
	return &LikeMomentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// LikeMoment 点赞（幂等）：不可见的动态不允许点赞，返回 NotFound。
func (l *LikeMomentLogic) LikeMoment(in *momentspb.LikeMomentRequest) (*momentspb.LikeMomentResponse, error) {
	viewer, err := viewerID(in.GetViewerId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	row, err := resolveMoment(l.ctx, l.svcCtx, in.GetMomentId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	friends, err := friendSetOf(l.ctx, l.svcCtx, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if !canView(viewer, row, friends) {
		return nil, rpcerror.ToStatus(apperror.NotFound(errMomentNotFound))
	}
	total, err := l.svcCtx.MomentModel.Like(l.ctx, row.Id, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.LikeMomentResponse{Liked: true, LikeCount: total}, nil
}
