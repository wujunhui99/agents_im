// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package auth

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type LoginWithEmailCodeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginWithEmailCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginWithEmailCodeLogic {
	return &LoginWithEmailCodeLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *LoginWithEmailCodeLogic) LoginWithEmailCode(req *types.LoginWithEmailCodeReq) (resp *types.AuthResp, err error) {
	email := strings.TrimSpace(req.Email)
	if email == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		return nil, apperror.InvalidArgument("email verification code is required")
	}
	result, err := l.svcCtx.LoginAuthRPC.LoginWithEmailCode(l.ctx, &authpb.LoginWithEmailCodeRequest{
		Email:   email,
		Code:    code,
		Device:  defaultDevice(req.Device, clientUserAgent(l.ctx)),
		LoginIp: clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}
