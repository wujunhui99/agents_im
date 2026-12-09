package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PasskeyLoginBeginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewPasskeyLoginBeginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyLoginBeginLogic {
	return &PasskeyLoginBeginLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// PasskeyLoginBegin 匿名开始 discoverable ceremony：不需要邮箱、账号或 client
// challenge。challenge 由服务端生成并只保存在 ceremony 存储里。
func (l *PasskeyLoginBeginLogic) PasskeyLoginBegin(in *auth.PasskeyLoginBeginRequest) (*auth.PasskeyLoginBeginResponse, error) {
	result, err := l.svcCtx.Passkeys.BeginLogin(l.ctx, in.GetClientIp())
	if err != nil {
		return nil, passkeyLoginError(err)
	}
	ceremonyID, publicKeyJSON, expiresIn := passkeyOptions(result)
	return &auth.PasskeyLoginBeginResponse{
		CeremonyId:       ceremonyID,
		PublicKeyJson:    publicKeyJSON,
		ExpiresInSeconds: expiresIn,
	}, nil
}
