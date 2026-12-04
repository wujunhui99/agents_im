package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AgentForgotPasswordLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentForgotPasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentForgotPasswordLogic {
	return &AgentForgotPasswordLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentForgotPasswordLogic) AgentForgotPassword(req *types.AgentForgotPasswordReq) (*types.AgentForgotPasswordResp, error) {
	result, err := l.svcCtx.AgentAuthRPC.RequestAgentPasswordReset(l.ctx, &authpb.AgentPasswordResetRequest{Email: req.Email})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentForgotPasswordResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentForgotPasswordData{
			Email:         result.GetEmail(),
			ExpireMinutes: int(result.GetExpireMinutes()),
		},
	}, nil
}
