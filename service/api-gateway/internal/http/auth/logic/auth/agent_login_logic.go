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

type AgentLoginLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentLoginLogic {
	return &AgentLoginLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentLoginLogic) AgentLogin(req *types.LoginReq) (*types.AuthResp, error) {
	if strings.TrimSpace(req.Identifier) != "" {
		return nil, apperror.InvalidArgument("identifier is no longer supported; use email")
	}
	if strings.TrimSpace(req.Email) == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	result, err := l.svcCtx.AgentAuthRPC.LoginAgent(l.ctx, &authpb.LoginRequest{
		Email:    req.Email,
		Password: req.Password,
		Device:   defaultDevice(req.Device, clientUserAgent(l.ctx)),
		LoginIp:  clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}
