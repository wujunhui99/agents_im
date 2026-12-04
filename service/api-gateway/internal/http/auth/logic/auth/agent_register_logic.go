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

type AgentRegisterLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentRegisterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentRegisterLogic {
	return &AgentRegisterLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentRegisterLogic) AgentRegister(req *types.AgentRegisterReq) (*types.AgentRegisterResp, error) {
	if strings.TrimSpace(req.Email) == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	result, err := l.svcCtx.AgentAuthRPC.RegisterAgent(l.ctx, &authpb.RegisterAgentRequest{
		Email:        req.Email,
		Password:     req.Password,
		DisplayName:  req.DisplayName,
		Name:         req.Name,
		Description:  req.Description,
		Capabilities: req.Capabilities,
		Model:        req.Model,
		Metadata:     req.Metadata,
		Scopes:       req.Scopes,
		Device:       req.Device,
		LoginIp:      clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentRegisterResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentRegisterData{
			UserID:        publicOrInternal(result.GetPublicUserId(), result.GetUserId()),
			Email:         result.GetEmail(),
			DisplayName:   result.GetDisplayName(),
			AccountType:   result.GetAccountType(),
			ClientID:      result.GetClientId(),
			ClientSecret:  result.GetClientSecret(),
			Scopes:        result.GetScopes(),
			EmailVerified: result.GetEmailVerified(),
			ExpireMinutes: int(result.GetExpireMinutes()),
		},
	}, nil
}
