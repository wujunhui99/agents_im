package auth

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

// changePasswordForbiddenMessage 与 identity-rpc 保持一致：账号不存在和
// Agent 账号都返回同一文案，不泄露账号类型/存在性。
const changePasswordForbiddenMessage = "password change is not allowed for this account"

type ChangePasswordLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewChangePasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangePasswordLogic {
	return &ChangePasswordLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// ChangePassword 处理 POST /auth/password：账号来自已认证 JWT（不接受 body 自报），
// 新密码交给 identity-rpc 校验并写入 auth_credentials。当前 JWT 与会话不受影响。
func (l *ChangePasswordLogic) ChangePassword(req *types.ChangePasswordReq) (*types.ChangePasswordResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	// Agent 账号没有人类密码重置流程；在 BFF 提前拒绝，避免把 agent token
	// 送进人类账号的修改密码路径。
	if ctxuser.IsAgent(l.ctx) {
		return nil, apperror.Forbidden(changePasswordForbiddenMessage)
	}

	if limiter := l.svcCtx.PasswordChangeLimiter; limiter != nil && !limiter.Allow(accountID) {
		return nil, apperror.RateLimited("too many password change attempts, try again later")
	}

	result, err := l.svcCtx.PasswordAuth.ChangePassword(l.ctx, &authpb.ChangePasswordRequest{
		AccountId: accountID,
		Password:  req.Password,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.ChangePasswordResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ChangePasswordData{
			Changed: result.GetChanged(),
		},
	}, nil
}
