package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RequestAgentPasswordResetLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRequestAgentPasswordResetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RequestAgentPasswordResetLogic {
	return &RequestAgentPasswordResetLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RequestAgentPasswordReset 发送 Agent 密码重置验证码。无论邮箱是否存在都返回
// 相同形状，避免枚举；冷却期内静默跳过。
func (l *RequestAgentPasswordResetLogic) RequestAgentPasswordReset(in *auth.AgentPasswordResetRequest) (*auth.AgentPasswordResetResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	const genericExpireMinutes = 10
	if _, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "agent",
	}); err != nil {
		if isNotFound(err) {
			return &auth.AgentPasswordResetResponse{Email: email, ExpireMinutes: genericExpireMinutes}, nil
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	expireMinutes, _, sendErr := sendEmailCode(l.ctx, l.svcCtx, agentResetEmailCode, email, false)
	if sendErr != nil {
		logx.WithContext(l.ctx).Errorf("send agent password reset email failed for %s: %v", email, sendErr)
		expireMinutes = genericExpireMinutes
	}
	if expireMinutes <= 0 {
		expireMinutes = genericExpireMinutes
	}
	return &auth.AgentPasswordResetResponse{Email: email, ExpireMinutes: int32(expireMinutes)}, nil
}
