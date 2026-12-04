package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	mcpscope "github.com/wujunhui99/agents_im/pkg/mcp/scope"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RotateAgentCredentialLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRotateAgentCredentialLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RotateAgentCredentialLogic {
	return &RotateAgentCredentialLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RotateAgentCredential 轮换 Agent 的 client_secret。调用者必须是该 Agent 本身
// 或 admin；旧 secret 立即失效，新 secret 只返回一次。
func (l *RotateAgentCredentialLogic) RotateAgentCredential(in *auth.RotateAgentCredentialRequest) (*auth.RotateAgentCredentialResponse, error) {
	target, actorID, err := resolveCredentialTarget(l.ctx, l.svcCtx, in.GetActorId(), in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	scopes := mcpscope.String(mcpscope.DefaultAgentScopes)
	if existing, err := l.svcCtx.AgentCredentials.FindActiveByAccountID(l.ctx, target.UserId); err == nil && existing.Scopes != "" {
		scopes = existing.Scopes
	}
	secret, err := generateAgentClientSecret()
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	secretHash, err := hashPassword(secret)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	cred, err := l.svcCtx.AgentCredentials.RotateCredential(l.ctx, target.UserId, secretHash, scopes)
	if err != nil {
		if err == model.ErrNotFound {
			return nil, rpcerror.ToStatus(apperror.NotFound("agent credential not found; re-register the agent"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	_ = actorID
	publicID := target.PublicUserId
	if publicID == "" {
		publicID = target.UserId
	}
	return &auth.RotateAgentCredentialResponse{
		AccountId:    publicID,
		PublicUserId: publicID,
		ClientId:     cred.ClientID,
		ClientSecret: secret,
		Scopes:       cred.Scopes,
	}, nil
}

// resolvedAgent 是凭证操作的目标投影（内部 id + 对外 id）。
type resolvedAgent struct {
	UserId       string
	PublicUserId string
}

// resolveCredentialTarget 校验 actor 权限并解析目标 Agent。账号参数可以传内部
// account_id 或 agt_ public id。
func resolveCredentialTarget(ctx context.Context, svcCtx *svc.ServiceContext, actorID, accountRef string) (*resolvedAgent, string, error) {
	actorID = strings.TrimSpace(actorID)
	accountRef = strings.TrimSpace(accountRef)
	if actorID == "" {
		actorID = accountRef
	}
	if accountRef == "" {
		accountRef = actorID
	}
	if actorID == "" {
		return nil, "", apperror.Unauthenticated("authenticated user is required")
	}
	actorType, err := svcCtx.AccountsGuard.FindAccountTypeByID(ctx, actorID)
	if err != nil {
		return nil, "", apperror.Unauthenticated("authenticated user is required")
	}
	userResp, err := svcCtx.Users.GetUserByID(ctx, &userclient.GetUserByIDRequest{UserId: accountRef})
	if err != nil {
		return nil, "", rpcerror.FromStatus(err)
	}
	user := userResp.GetUser()
	accountType, ok := sharemodel.NormalizeAccountType(user.GetAccountType())
	if !ok || accountType != sharemodel.AccountTypeAgent {
		return nil, "", apperror.InvalidArgument("target account is not an agent")
	}
	if actorID != user.GetUserId() && actorType != sharemodel.AccountTypeDBAdmin {
		return nil, "", apperror.Forbidden("only the agent itself or an admin can manage credentials")
	}
	return &resolvedAgent{UserId: user.GetUserId(), PublicUserId: user.GetPublicUserId()}, actorID, nil
}
