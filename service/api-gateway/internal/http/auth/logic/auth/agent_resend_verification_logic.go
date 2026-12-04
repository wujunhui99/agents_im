package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AgentResendVerificationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentResendVerificationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentResendVerificationLogic {
	return &AgentResendVerificationLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentResendVerificationLogic) AgentResendVerification(req *types.AgentResendVerificationReq) (*types.AgentResendVerificationResp, error) {
	result, err := l.svcCtx.AgentAuthRPC.ResendAgentVerification(l.ctx, &authpb.ResendAgentVerificationRequest{Email: req.Email})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentResendVerificationResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentResendVerificationData{
			Email:         result.GetEmail(),
			ExpireMinutes: int(result.GetExpireMinutes()),
		},
	}, nil
}
