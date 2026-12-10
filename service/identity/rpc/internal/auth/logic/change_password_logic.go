package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

// changePasswordForbiddenMessage 同时用于「账号不存在」与「账号类型不允许」，
// 避免调用方经本接口枚举账号或探测 Agent 账号。
const changePasswordForbiddenMessage = "password change is not allowed for this account"

type ChangePasswordLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewChangePasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangePasswordLogic {
	return &ChangePasswordLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// ChangePassword 更新已认证人类账号的密码（toC 忘记密码第二步）。
//
// 调用约束：account_id 由 api-gateway 从已认证 JWT 注入，不是客户端自报字段；
// identity-rpc 是集群内服务，HTTP 鉴权边界在 BFF。这里只接受 human/admin/test
// （admin 按人类管理员处理），agent 账号与不存在的账号返回同一条 Forbidden，
// 不泄露账号是否存在。
//
// 会话语义：只替换 auth_credentials 的 bcrypt 哈希，不吊销任何会话；当前 JWT
// 与其它设备既有会话保持现有单设备语义，调用方不会被本次请求踢下线。
func (l *ChangePasswordLogic) ChangePassword(in *auth.ChangePasswordRequest) (*auth.ChangePasswordResponse, error) {
	accountID := strings.TrimSpace(in.GetAccountId())
	if accountID == "" {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("authenticated user is required"))
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	accountType, err := l.svcCtx.AccountsGuard.FindAccountTypeByID(l.ctx, accountID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.Forbidden(changePasswordForbiddenMessage))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if !allowsPasswordChange(accountType) {
		return nil, rpcerror.ToStatus(apperror.Forbidden(changePasswordForbiddenMessage))
	}

	hash, err := hashPassword(in.GetPassword())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if _, err := l.svcCtx.Credentials.UpsertPassword(l.ctx, accountID, hash, passwordAlgoDBBcrypt); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &auth.ChangePasswordResponse{Changed: true}, nil
}

// allowsPasswordChange 只放行人类账号（admin/user/test）；agent 账号与未知
// account_type 一律拒绝，新增类型必须显式在此登记。
func allowsPasswordChange(accountTypeDB int64) bool {
	switch accountTypeDB {
	case sharemodel.AccountTypeDBAdmin, sharemodel.AccountTypeDBUser, sharemodel.AccountTypeDBTest:
		return true
	default:
		return false
	}
}
