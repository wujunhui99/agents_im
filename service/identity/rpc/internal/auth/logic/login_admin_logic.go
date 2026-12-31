package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type LoginAdminLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLoginAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginAdminLogic {
	return &LoginAdminLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// LoginAdmin 是管理控制台的密码登录：只接受 account_type=admin 的人类账号。
// 普通用户、测试账号、Agent 与不存在的邮箱都返回同一条 Unauthenticated 文案，
// 避免枚举账号，也确保用户端仍然只能走无密码登录。
func (l *LoginAdminLogic) LoginAdmin(in *auth.LoginRequest) (*auth.AuthResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	cred, err := l.svcCtx.Credentials.FindAuthByEmailAndKind(l.ctx, email, sharemodel.AccountKindHuman)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if cred.AccountType != model.AccountTypeDBAdmin {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	if !verifyPassword(in.GetPassword(), cred.PasswordHash, cred.PasswordAlgo) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	userResp, err := l.svcCtx.Users.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: cred.AccountID})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := userResp.GetUser()
	if user == nil || user.GetAccountType() != string(sharemodel.AccountTypeAdmin) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	resp, err := issueToken(l.ctx, l.svcCtx, user, in.GetDevice(), in.GetLoginIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
