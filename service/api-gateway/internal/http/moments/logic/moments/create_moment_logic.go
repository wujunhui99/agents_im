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

type CreateMomentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateMomentLogic {
	return &CreateMomentLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// CreateMoment 发布一条动态：先校验图片属于当前用户且已上传完成，再落库并回读完整视图。
func (l *CreateMomentLogic) CreateMoment(req *types.CreateMomentReq) (*types.MomentResp, error) {
	viewer, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if len(req.MediaIDs) > 0 {
		if err := validateMomentMedia(l.ctx, l.svcCtx, viewer, req.MediaIDs); err != nil {
			return nil, err
		}
	}
	result, err := l.svcCtx.MomentsRPC.CreateMoment(l.ctx, &momentspb.CreateMomentRequest{
		ViewerId:   viewer,
		Content:    req.Content,
		Visibility: req.Visibility,
		MediaIds:   req.MediaIDs,
	})
	if err != nil {
		return nil, apiError(err)
	}
	items := []*momentspb.Moment{result.GetMoment()}
	h, err := hydrateMoments(l.ctx, l.svcCtx, items)
	if err != nil {
		return nil, err
	}
	return &types.MomentResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.MomentData{Moment: momentFromRPC(result.GetMoment(), viewer, h)},
	}, nil
}
