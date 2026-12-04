package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AgentVerifyEmailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentVerifyEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentVerifyEmailLogic {
	return &AgentVerifyEmailLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentVerifyEmailLogic) AgentVerifyEmail(req *types.AgentVerifyEmailReq) (*types.AgentVerifyEmailResp, error) {
	result, err := l.svcCtx.AgentAuthRPC.VerifyAgentEmail(l.ctx, &authpb.VerifyAgentEmailRequest{
		Email: req.Email,
		Code:  req.Code,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentVerifyEmailResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentVerifyEmailData{
			UserID:        publicOrInternal(result.GetPublicUserId(), result.GetUserId()),
			Email:         result.GetEmail(),
			EmailVerified: result.GetEmailVerified(),
		},
	}, nil
}
