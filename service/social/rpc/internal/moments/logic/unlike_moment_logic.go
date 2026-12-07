package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type UnlikeMomentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUnlikeMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnlikeMomentLogic {
	return &UnlikeMomentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// UnlikeMoment 取消点赞（幂等）：不可见的动态返回 NotFound。
func (l *UnlikeMomentLogic) UnlikeMoment(in *momentspb.UnlikeMomentRequest) (*momentspb.UnlikeMomentResponse, error) {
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
	total, err := l.svcCtx.MomentModel.Unlike(l.ctx, row.Id, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.UnlikeMomentResponse{Liked: false, LikeCount: total}, nil
}
