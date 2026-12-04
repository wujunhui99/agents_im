package logic

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type VerifyAgentEmailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewVerifyAgentEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VerifyAgentEmailLogic {
	return &VerifyAgentEmailLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// VerifyAgentEmail 消费 Agent 注册验证码并把账号标记为已验证。
// 验证码不存在/过期/错误统一返回同一文案，不泄露账号是否存在。
func (l *VerifyAgentEmailLogic) VerifyAgentEmail(in *auth.VerifyAgentEmailRequest) (*auth.VerifyAgentEmailResponse, error) {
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
	verifiedAt, err := consumeEmailCode(l.ctx, l.svcCtx, model.EmailVerificationPurposeAgentRegister, email, in.GetCode())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	updated, err := l.svcCtx.Accounts.SetAccountEmailVerified(l.ctx, &userclient.SetAccountEmailVerifiedRequest{
		Email:       email,
		AccountType: "agent",
		VerifiedAt:  formatTime(verifiedAt),
	})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	if verifiedAt.IsZero() {
		verifiedAt = time.Now().UTC()
	}
	user := updated.GetUser()
	publicID := user.GetPublicUserId()
	if publicID == "" {
		publicID = userResp.GetUser().GetPublicUserId()
	}
	return &auth.VerifyAgentEmailResponse{
		UserId:        publicID,
		PublicUserId:  publicID,
		Email:         email,
		EmailVerified: true,
	}, nil
}
