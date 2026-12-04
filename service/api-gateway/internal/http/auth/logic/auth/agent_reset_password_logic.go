package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type AgentResetPasswordLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentResetPasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentResetPasswordLogic {
	return &AgentResetPasswordLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *AgentResetPasswordLogic) AgentResetPassword(req *types.AgentResetPasswordReq) (*types.AgentResetPasswordResp, error) {
	result, err := l.svcCtx.AgentAuthRPC.ResetAgentPassword(l.ctx, &authpb.ResetAgentPasswordRequest{
		Email:    req.Email,
		Code:     req.Code,
		Password: req.Password,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentResetPasswordResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.AgentResetPasswordData{Reset: result.GetReset_()},
	}, nil
}
