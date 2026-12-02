package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type LoginLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginLogic {
	return &LoginLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// Login 只接受 email（trim + 小写归一化）。账号不存在、密码错误、email 非法
// 都返回同一条 Unauthenticated 文案，避免枚举账号。
func (l *LoginLogic) Login(in *auth.LoginRequest) (*auth.AuthResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	cred, err := l.svcCtx.Credentials.FindAuthByEmail(l.ctx, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if !verifyPassword(in.GetPassword(), cred.PasswordHash, cred.PasswordAlgo) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	// 用户资料读经 user 域（注册/登录的控制流耦合，#551 既有 rpc 互调例外）。
	userResp, err := l.svcCtx.Users.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: cred.AccountID})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}

	resp, err := issueToken(l.ctx, l.svcCtx, userResp.GetUser(), in.GetDevice(), in.GetLoginIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
