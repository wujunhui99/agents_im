// Code scaffolded by goctl. Safe to edit.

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

type LoginAdminWithPasswordLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginAdminWithPasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginAdminWithPasswordLogic {
	return &LoginAdminWithPasswordLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// LoginAdminWithPassword authenticates the standalone admin console with
// email + password. The RPC rejects every non-admin account, so the ordinary
// user surfaces stay passwordless.
func (l *LoginAdminWithPasswordLogic) LoginAdminWithPassword(req *types.LoginReq) (resp *types.AuthResp, err error) {
	if strings.TrimSpace(req.Identifier) != "" {
		return nil, apperror.InvalidArgument("identifier is no longer supported; use email")
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	if strings.TrimSpace(req.Password) == "" {
		return nil, apperror.InvalidArgument("password is required")
	}
	if l.svcCtx.AdminLoginLimiter == nil {
		return nil, apperror.Internal("admin login limiter is not configured")
	}
	key := clientIP(l.ctx) + "|" + strings.ToLower(email)
	if !l.svcCtx.AdminLoginLimiter.Allow(key) {
		return nil, apperror.RateLimited("too many login attempts, please try again later")
	}
	result, err := l.svcCtx.AdminAuthRPC.Login(l.ctx, &authpb.LoginRequest{
		Email:    email,
		Password: req.Password,
		Device:   req.Device,
		LoginIp:  clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}
