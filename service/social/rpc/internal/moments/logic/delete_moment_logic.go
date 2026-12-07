package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type DeleteMomentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewDeleteMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteMomentLogic {
	return &DeleteMomentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// DeleteMoment 软删自己的动态。非作者统一 NotFound（不泄漏他人动态是否存在/可见性）。
func (l *DeleteMomentLogic) DeleteMoment(in *momentspb.DeleteMomentRequest) (*momentspb.DeleteMomentResponse, error) {
	viewer, err := viewerID(in.GetViewerId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	row, err := resolveMoment(l.ctx, l.svcCtx, in.GetMomentId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if row.AuthorId != viewer {
		return nil, rpcerror.ToStatus(apperror.NotFound(errMomentNotFound))
	}
	deleted, err := l.svcCtx.MomentModel.SoftDelete(l.ctx, row.Id)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.DeleteMomentResponse{Deleted: deleted}, nil
}
