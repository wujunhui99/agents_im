package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListPasskeysLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListPasskeysLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListPasskeysLogic {
	return &ListPasskeysLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// ListPasskeys 返回当前登录账号自己的凭证；account_id 只来自 BFF 的 JWT。
func (l *ListPasskeysLogic) ListPasskeys(in *auth.ListPasskeysRequest) (*auth.ListPasskeysResponse, error) {
	accountID, err := normalizePasskeyAccountID(in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	credentials, fallbackAvailable, err := l.svcCtx.Passkeys.List(l.ctx, accountID)
	if err != nil {
		return nil, passkeyRegistrationError(err)
	}
	items := make([]*auth.PasskeyCredential, 0, len(credentials))
	for _, credential := range credentials {
		items = append(items, passkeyCredentialData(credential))
	}
	return &auth.ListPasskeysResponse{
		Credentials:            items,
		FallbackLoginAvailable: fallbackAvailable,
	}, nil
}
