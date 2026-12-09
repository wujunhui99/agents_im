package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RenamePasskeyLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRenamePasskeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RenamePasskeyLogic {
	return &RenamePasskeyLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RenamePasskey 只允许改当前账号自己的凭证名称；归属不符返回 NotFound，避免枚举。
func (l *RenamePasskeyLogic) RenamePasskey(in *auth.RenamePasskeyRequest) (*auth.PasskeyCredentialResponse, error) {
	accountID, err := normalizePasskeyAccountID(in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	credential, err := l.svcCtx.Passkeys.Rename(l.ctx, accountID, in.GetPasskeyId(), in.GetName())
	if err != nil {
		return nil, passkeyRegistrationError(err)
	}
	return &auth.PasskeyCredentialResponse{Credential: passkeyCredentialData(credential)}, nil
}
