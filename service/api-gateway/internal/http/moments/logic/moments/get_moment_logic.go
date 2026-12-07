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

type GetMomentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetMomentLogic {
	return &GetMomentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *GetMomentLogic) GetMoment(req *types.MomentPathReq) (*types.MomentResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.MomentsRPC.GetMoment(l.ctx, &momentspb.GetMomentRequest{
		ViewerId: viewer,
		MomentId: req.MomentID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	h, err := hydrateMoments(l.ctx, l.svcCtx, []*momentspb.Moment{result.GetMoment()})
	if err != nil {
		return nil, err
	}
	return &types.MomentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.MomentData{Moment: momentFromRPC(result.GetMoment(), viewer, h)},
	}, nil
}
