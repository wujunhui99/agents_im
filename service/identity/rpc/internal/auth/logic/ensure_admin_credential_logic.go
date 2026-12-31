package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type EnsureAdminCredentialLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewEnsureAdminCredentialLogic(ctx context.Context, svcCtx *svc.ServiceContext) *EnsureAdminCredentialLogic {
	return &EnsureAdminCredentialLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// EnsureAdminCredential 创建或重置管理员账号的密码凭据。它只服务管理控制台：
// 非 admin 账号一律拒绝。api-gateway 启动时仅在 ADMIN_BOOTSTRAP_PASSWORD 已配置时
// 调用；配置的密码是该管理员账号的权威值，更新 secret 并重启即可轮换密码。
func (l *EnsureAdminCredentialLogic) EnsureAdminCredential(in *auth.EnsureAdminCredentialRequest) (*auth.EnsureAdminCredentialResponse, error) {
	userID := strings.TrimSpace(in.GetUserId())
	if userID == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("user_id is required"))
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	accountType, err := l.svcCtx.AccountsGuard.FindAccountTypeByID(l.ctx, userID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("account not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if accountType != model.AccountTypeDBAdmin {
		return nil, rpcerror.ToStatus(apperror.Forbidden("credential ensure is only allowed for admin accounts"))
	}

	hash, err := hashPassword(in.GetPassword())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	created, err := l.svcCtx.Credentials.UpsertPassword(l.ctx, userID, hash, passwordAlgoDBBcrypt)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &auth.EnsureAdminCredentialResponse{
		UserId:  userID,
		Created: created,
	}, nil
}
