package logic

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type SendLoginEmailCodeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSendLoginEmailCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SendLoginEmailCodeLogic {
	return &SendLoginEmailCodeLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// SendLoginEmailCode 只对已存在的人类账号发送登录验证码；邮箱不存在、冷却期
// 内、邮件服务失败都返回同一形状，避免枚举账号。验证码用途独立于注册/Agent。
func (l *SendLoginEmailCodeLogic) SendLoginEmailCode(in *auth.LoginEmailCodeRequest) (*auth.LoginEmailCodeResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	generic := &auth.LoginEmailCodeResponse{
		Email:         email,
		ExpireMinutes: int32(registrationCodeTTL / time.Minute),
	}

	// 账号存在性是“是否真的发信”的唯一开关；返回值不因结果不同而变化。
	if _, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "human",
	}); err != nil {
		if isNotFound(err) {
			return generic, nil
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}

	expireMinutes, _, sendErr := sendEmailCode(l.ctx, l.svcCtx, loginEmailCode, email, false)
	if sendErr != nil {
		// 不把邮件服务错误暴露给调用方，否则存在/不存在邮箱的响应可被区分。
		l.Logger.Errorf("send login email code failed: %v", sendErr)
		expireMinutes = int(registrationCodeTTL / time.Minute)
	}
	if expireMinutes <= 0 {
		expireMinutes = int(registrationCodeTTL / time.Minute)
	}
	return &auth.LoginEmailCodeResponse{Email: email, ExpireMinutes: int32(expireMinutes)}, nil
}
