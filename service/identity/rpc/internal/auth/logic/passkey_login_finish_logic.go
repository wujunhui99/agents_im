package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/passkey"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PasskeyLoginFinishLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewPasskeyLoginFinishLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyLoginFinishLogic {
	return &PasskeyLoginFinishLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// PasskeyLoginFinish 校验 assertion 后复用既有 issueToken 签发 JWT + 活跃会话。
// 不新建会话体系，也不信任客户端传入的邮箱/账号。
func (l *PasskeyLoginFinishLogic) PasskeyLoginFinish(in *auth.PasskeyLoginFinishRequest) (*auth.AuthResponse, error) {
	result, err := l.svcCtx.Passkeys.FinishLogin(l.ctx, in.GetCeremonyId(), in.GetCredentialJson(), in.GetClientIp())
	if err != nil {
		// 统一失败：不区分未知 credential、已撤销、账号禁用或验签失败。
		l.Errorf("passkey login rejected: category=%v", err)
		return nil, passkeyLoginError(err)
	}
	userResp, err := l.svcCtx.Users.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: result.AccountID})
	if err != nil {
		l.Errorf("passkey login user lookup failed: category=%v", err)
		return nil, passkeyLoginError(passkey.ErrIneligibleAccount)
	}
	resp, err := issueToken(l.ctx, l.svcCtx, userResp.GetUser(), in.GetDevice(), in.GetClientIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
