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

type LoginLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginLogic {
	return &LoginLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *LoginLogic) Login(req *types.LoginReq) (resp *types.AuthResp, err error) {
	// identifier 已废弃：明确 400，不做隐式映射，避免旧客户端把用户名当邮箱。
	if strings.TrimSpace(req.Identifier) != "" {
		return nil, apperror.InvalidArgument("identifier is no longer supported; use email")
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	result, err := l.svcCtx.AuthRPC.Login(l.ctx, &authpb.LoginRequest{
		Email:    email,
		Password: req.Password,
		Device:   defaultDevice(req.Device, clientUserAgent(l.ctx)),
		LoginIp:  clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}
