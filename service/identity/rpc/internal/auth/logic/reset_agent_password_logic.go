package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ResetAgentPasswordLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewResetAgentPasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ResetAgentPasswordLogic {
	return &ResetAgentPasswordLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// ResetAgentPassword 消费 Agent 重置验证码并更新密码。验证码错误/账号不存在
// 统一返回同一文案。
func (l *ResetAgentPasswordLogic) ResetAgentPassword(in *auth.ResetAgentPasswordRequest) (*auth.ResetAgentPasswordResponse, error) {
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("email verification code is invalid or expired"))
	}
	userResp, err := l.svcCtx.Accounts.GetAccountByEmail(l.ctx, &userclient.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "agent",
	})
	if err != nil {
		if isNotFound(err) {
			return nil, rpcerror.ToStatus(apperror.InvalidArgument("email verification code is invalid or expired"))
		}
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	if _, err := consumeEmailCode(l.ctx, l.svcCtx, model.EmailVerificationPurposeAgentReset, email, in.GetCode()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	hash, err := hashPassword(in.GetPassword())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if _, err := l.svcCtx.Credentials.UpsertPassword(l.ctx, userResp.GetUser().GetUserId(), hash, passwordAlgoDBBcrypt); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &auth.ResetAgentPasswordResponse{Reset_: true}, nil
}
