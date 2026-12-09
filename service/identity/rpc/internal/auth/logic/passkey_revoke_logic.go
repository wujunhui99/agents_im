package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RevokePasskeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRevokePasskeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokePasskeyLogic {
	return &RevokePasskeyLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RevokePasskey 撤销自己的凭证。删除最后一个且账号没有密码/已验证邮箱时返回
// PASSKEY_LAST_CREDENTIAL（HTTP 409），不会悄悄让账号失去登录方式。
func (l *RevokePasskeyLogic) RevokePasskey(in *auth.RevokePasskeyRequest) (*auth.RevokePasskeyResponse, error) {
	accountID, err := normalizePasskeyAccountID(in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	remaining, err := l.svcCtx.Passkeys.Revoke(l.ctx, accountID, in.GetPasskeyId())
	if err != nil {
		return nil, passkeyRegistrationError(err)
	}
	return &auth.RevokePasskeyResponse{Revoked: true, RemainingCount: int32(remaining)}, nil
}
