// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type SendLoginEmailCodeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSendLoginEmailCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SendLoginEmailCodeLogic {
	return &SendLoginEmailCodeLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *SendLoginEmailCodeLogic) SendLoginEmailCode(req *types.LoginEmailCodeReq) (resp *types.LoginEmailCodeResp, err error) {
	result, err := l.svcCtx.LoginAuthRPC.SendLoginEmailCode(l.ctx, &authpb.LoginEmailCodeRequest{
		Email: req.Email,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.LoginEmailCodeResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.LoginEmailCodeData{
			Email:         result.GetEmail(),
			ExpireMinutes: int(result.GetExpireMinutes()),
		},
	}, nil
}
