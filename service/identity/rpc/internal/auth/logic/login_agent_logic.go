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

type LoginAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLoginAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginAgentLogic {
	return &LoginAgentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// LoginAgent 只按 account_type=agent 查凭据。未验证邮箱不签发 token。
func (l *LoginAgentLogic) LoginAgent(in *auth.LoginRequest) (*auth.AuthResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}

	cred, err := l.svcCtx.Credentials.FindAuthByEmailAndKind(l.ctx, email, sharemodel.AccountKindAgent)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if !verifyPassword(in.GetPassword(), cred.PasswordHash, cred.PasswordAlgo) {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("invalid email or password"))
	}
	// 邮箱验证是硬门槛：未验证的 Agent 不能登录/换 token。
	if !cred.EmailVerifiedAt.Valid {
		return nil, rpcerror.ToStatus(apperror.Unauthenticated("email is not verified"))
	}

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
