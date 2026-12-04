package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RegisterAgentLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRegisterAgentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegisterAgentLogic {
	return &RegisterAgentLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RegisterAgent 创建独立 Agent 账号：account_type=agent、agt_ public_id、
// agent_profiles 行、密码凭据与一次性 client_id/client_secret。
//
// 注册不签发 token：先发送邮箱验证码，/agent/auth/verify-email 验证后才能登录。
// 同一邮箱的人类账号不受影响（唯一性按 human/agent 分类）。
func (l *RegisterAgentLogic) RegisterAgent(in *auth.RegisterAgentRequest) (*auth.RegisterAgentResponse, error) {
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if isSyntheticEmail(email) {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("email domain is reserved"))
	}
	// 只检查 Agent 类型内是否已存在；人类账号同邮箱是允许的，且不能泄露其存在。
	exists, err := l.svcCtx.Credentials.EmailExistsByKind(l.ctx, email, sharemodel.AccountKindAgent)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if exists {
		return nil, rpcerror.ToStatus(apperror.AlreadyExists("agent account with this email already exists"))
	}

	scopes, err := normalizeAgentScopes(in.GetScopes())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	created, err := l.svcCtx.Users.CreateUser(l.ctx, &userclient.CreateUserRequest{
		Email:       email,
		DisplayName: in.GetDisplayName(),
		Name:        in.GetName(),
		AccountType: string(sharemodel.AccountTypeAgent),
		// email_verified_at 留空：验证码消费后才由 SetAccountEmailVerified 写入。
		Description:  in.GetDescription(),
		Capabilities: in.GetCapabilities(),
		Model:        in.GetModel(),
		Metadata:     in.GetMetadata(),
	})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := created.GetUser()
	accountID := user.GetUserId()
	publicID := user.GetPublicUserId()
	if publicID == "" {
		publicID = accountID
	}

	passwordHash, err := hashPassword(in.GetPassword())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if err := l.svcCtx.Credentials.InsertCredential(l.ctx, accountID, passwordHash, passwordAlgoDBBcrypt); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	secret, err := generateAgentClientSecret()
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	secretHash, err := hashPassword(secret)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// client_id 复用对外 agt_ public id（与后续 OAuth token 的 client_id 一致）。
	if err := l.svcCtx.AgentCredentials.UpsertCredential(l.ctx, accountID, publicID, secretHash, scopes); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	expireMinutes, _, sendErr := sendEmailCode(l.ctx, l.svcCtx, agentRegisterEmailCode, email, true)
	if sendErr != nil {
		// 账号与凭证已经落库；验证邮件失败不应丢掉只返回一次的 client_secret。
		// 客户端可调用 resend-verification 重发；返回值里 expire_minutes=0 表示
		// 本次未发出。运维告警依赖日志。
		logx.WithContext(l.ctx).Errorf("send agent verification email failed for %s: %v", email, sendErr)
		expireMinutes = 0
	}

	return &auth.RegisterAgentResponse{
		UserId:        publicID,
		PublicUserId:  publicID,
		Email:         email,
		AccountType:   string(sharemodel.AccountTypeAgent),
		ClientId:      publicID,
		ClientSecret:  secret,
		Scopes:        scopes,
		EmailVerified: false,
		ExpireMinutes: int32(expireMinutes),
		DisplayName:   user.GetDisplayName(),
	}, nil
}
