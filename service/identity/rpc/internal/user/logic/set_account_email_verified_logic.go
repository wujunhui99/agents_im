package logic

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type SetAccountEmailVerifiedLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSetAccountEmailVerifiedLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SetAccountEmailVerifiedLogic {
	return &SetAccountEmailVerifiedLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// SetAccountEmailVerified 在 auth 域消费验证码后把账号标记为已验证。
// 只更新未验证账号；重复调用幂等。
func (l *SetAccountEmailVerifiedLogic) SetAccountEmailVerified(in *userpb.SetAccountEmailVerifiedRequest) (*userpb.UserResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	kind, ok := parseAccountKind(in.GetAccountType())
	if !ok {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("account_type is required and must be human or agent"))
	}
	verifiedAt := time.Now().UTC()
	if raw := strings.TrimSpace(in.GetVerifiedAt()); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, rpcerror.ToStatus(apperror.InvalidArgument("verified_at must be RFC3339 or empty"))
		}
		verifiedAt = parsed.UTC()
	}
	ap, err := l.svcCtx.Accounts.SetEmailVerified(l.ctx, email, kind, verifiedAt)
	if err != nil {
		return nil, rpcerror.ToStatus(mapReadError(err))
	}
	return toUserResponse(ap), nil
}
