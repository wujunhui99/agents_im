package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetMomentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetMomentLogic {
	return &GetMomentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// GetMoment 读取单条动态（含评论）。不可见时统一返回 NotFound，不泄漏动态是否存在。
func (l *GetMomentLogic) GetMoment(in *momentspb.GetMomentRequest) (*momentspb.GetMomentResponse, error) {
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
	views, err := loadMomentViews(l.ctx, l.svcCtx, []*momentmodel.Moment{row}, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.GetMomentResponse{Moment: views[0]}, nil
}
