package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

// invalidLoginCodeMessage 用于账号不存在、验证码错误/过期、尝试次数超限，
// 统一返回 401，不区分具体原因。
const invalidLoginCodeMessage = "email verification code is invalid or expired"

type LoginWithEmailCodeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLoginWithEmailCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginWithEmailCodeLogic {
	return &LoginWithEmailCodeLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// LoginWithEmailCode 消费邮箱登录验证码并签发与密码登录相同的 token/session。
// 账号不存在、验证码错误/过期、尝试超限都返回同一条 Unauthenticated。
func (l *LoginWithEmailCodeLogic) LoginWithEmailCode(in *auth.LoginWithEmailCodeRequest) (*auth.AuthResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated(invalidLoginCodeMessage))
	}
	code := strings.TrimSpace(in.GetCode())
	if err := validateVerificationCodeFormat(code); err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated(invalidLoginCodeMessage))
	}

	userResp, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "human",
	})
	if err != nil {
		if isNotFound(err) {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated(invalidLoginCodeMessage))
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}

	if _, err := consumeEmailCode(l.ctx, l.svcCtx, model.EmailVerificationPurposeLogin, email, code); err != nil {
		if appErr := apperror.From(err); appErr.Code == apperror.CodeInvalidArgument || appErr.Code == apperror.CodeRateLimited {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated(invalidLoginCodeMessage))
		}
		return nil, rpcerror.ToStatus(err)
	}

	resp, err := issueToken(l.ctx, l.svcCtx, userResp.GetUser(), in.GetDevice(), in.GetLoginIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
