package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PasskeyRegistrationFinishLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewPasskeyRegistrationFinishLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyRegistrationFinishLogic {
	return &PasskeyRegistrationFinishLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// PasskeyRegistrationFinish 校验 attestation 并保存公钥凭证。attestation 原文
// 只用于本次校验，不落库、不写日志。
func (l *PasskeyRegistrationFinishLogic) PasskeyRegistrationFinish(in *auth.PasskeyRegistrationFinishRequest) (*auth.PasskeyCredentialResponse, error) {
	accountID, err := normalizePasskeyAccountID(in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	credential, err := l.svcCtx.Passkeys.FinishRegistration(l.ctx, accountID, in.GetCeremonyId(),
		in.GetCredentialJson(), in.GetName(), in.GetClientIp())
	if err != nil {
		l.Errorf("passkey registration finish rejected: account=%s category=%v", accountID, err)
		return nil, passkeyRegistrationError(err)
	}
	return &auth.PasskeyCredentialResponse{Credential: passkeyCredentialData(credential)}, nil
}
