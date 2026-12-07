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

type DeleteMomentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeleteMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteMomentLogic {
	return &DeleteMomentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *DeleteMomentLogic) DeleteMoment(req *types.MomentPathReq) (*types.DeleteMomentResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.MomentsRPC.DeleteMoment(l.ctx, &momentspb.DeleteMomentRequest{
		ViewerId: viewer,
		MomentId: req.MomentID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.DeleteMomentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.DeleteMomentData{Deleted: result.GetDeleted()},
	}, nil
}
