// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package user

import (
	"context"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetAccountByEmailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetAccountByEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAccountByEmailLogic {
	return &GetAccountByEmailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetAccountByEmailLogic) GetAccountByEmail(req *types.GetUserByEmailReq) (resp *types.UserResp, err error) {
	userResp, err := l.svcCtx.UserRPC.GetUserByEmail(l.ctx, &userpb.GetUserByEmailRequest{
		Email: req.Email,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return userRespFromRPC(userResp)
}
