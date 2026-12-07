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

type UnlikeMomentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnlikeMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnlikeMomentLogic {
	return &UnlikeMomentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *UnlikeMomentLogic) UnlikeMoment(req *types.MomentPathReq) (*types.MomentLikeResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.MomentsRPC.UnlikeMoment(l.ctx, &momentspb.UnlikeMomentRequest{
		ViewerId: viewer,
		MomentId: req.MomentID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.MomentLikeResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.MomentLikeData{Liked: result.GetLiked(), LikeCount: result.GetLikeCount()},
	}, nil
}
