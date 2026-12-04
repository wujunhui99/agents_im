package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ResendAgentVerificationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewResendAgentVerificationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResendAgentVerificationLogic {
	return &ResendAgentVerificationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// ResendAgentVerification 重发 Agent 验证码。无论邮箱是否存在/已验证都返回
// 相同形状，避免枚举账号；冷却期内静默跳过。
func (l *ResendAgentVerificationLogic) ResendAgentVerification(in *auth.ResendAgentVerificationRequest) (*auth.ResendAgentVerificationResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	const genericExpireMinutes = 10
	userResp, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "agent",
	})
	if err != nil {
		if isNotFound(err) {
			return &auth.ResendAgentVerificationResponse{Email: email, ExpireMinutes: genericExpireMinutes}, nil
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	// 已存在的 Agent 无论是否已验证都发送一枚新验证码（已验证时验证接口是
	// 幂等 no-op）；响应形状保持不变，不泄露验证状态。
	_ = userResp
	expireMinutes, _, sendErr := sendEmailCode(l.ctx, l.svcCtx, agentRegisterEmailCode, email, false)
	if sendErr != nil {
		// 不向调用方泄露账号是否存在/邮件通道状态；记录日志供运维排查。
		logx.WithContext(l.ctx).Errorf("resend agent verification email failed for %s: %v", email, sendErr)
		expireMinutes = genericExpireMinutes
	}
	if expireMinutes <= 0 {
		expireMinutes = genericExpireMinutes
	}
	return &auth.ResendAgentVerificationResponse{Email: email, ExpireMinutes: int32(expireMinutes)}, nil
}

// isNotFound 判断 rpc 错误是否映射为 NotFound。
func isNotFound(err error) bool {
	var appErr *apperror.Error
	return errors.As(rpcerror.FromStatus(err), &appErr) && appErr.Code == apperror.CodeNotFound
}
