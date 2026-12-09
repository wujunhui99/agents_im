package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PasskeyRegistrationBeginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewPasskeyRegistrationBeginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyRegistrationBeginLogic {
	return &PasskeyRegistrationBeginLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// PasskeyRegistrationBegin 需要现有登录态：account_id 由 BFF 从 JWT 注入，不接受
// 匿名注册或客户端传入的邮箱。
func (l *PasskeyRegistrationBeginLogic) PasskeyRegistrationBegin(in *auth.PasskeyRegistrationBeginRequest) (*auth.PasskeyRegistrationBeginResponse, error) {
	accountID, err := normalizePasskeyAccountID(in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	userResp, err := l.svcCtx.Users.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: accountID})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := userResp.GetUser()
	result, err := l.svcCtx.Passkeys.BeginRegistration(l.ctx, accountID, user.GetEmail(), user.GetDisplayName(), in.GetClientIp())
	if err != nil {
		l.Errorf("passkey registration begin rejected: account=%s category=%v", accountID, err)
		return nil, passkeyRegistrationError(err)
	}
	ceremonyID, publicKeyJSON, expiresIn := passkeyOptions(result)
	return &auth.PasskeyRegistrationBeginResponse{
		CeremonyId:       ceremonyID,
		PublicKeyJson:    publicKeyJSON,
		ExpiresInSeconds: expiresIn,
	}, nil
}
