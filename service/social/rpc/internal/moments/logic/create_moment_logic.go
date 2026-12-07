package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateMomentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateMomentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateMomentLogic {
	return &CreateMomentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// CreateMoment 发布一条动态：校验正文/可见范围/图片数量后落库（图片与动态同事务）。
// BFF 负责确认图片属于发布者本人且已 ready，本方法只做动态域内的校验。
func (l *CreateMomentLogic) CreateMoment(in *momentspb.CreateMomentRequest) (*momentspb.CreateMomentResponse, error) {
	viewer, err := viewerID(in.GetViewerId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	content, visibility, err := validateCreateMoment(in.GetContent(), in.GetVisibility(), in.GetMediaIds())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	mediaIDs, err := resolveMediaIDs(l.ctx, l.svcCtx, in.GetMediaIds())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	row, err := l.svcCtx.MomentModel.CreateMoment(l.ctx, viewer, content, visibility, mediaIDs)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	views, err := loadMomentViews(l.ctx, l.svcCtx, []*momentmodel.Moment{row}, viewer)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &momentspb.CreateMomentResponse{Moment: views[0]}, nil
}
