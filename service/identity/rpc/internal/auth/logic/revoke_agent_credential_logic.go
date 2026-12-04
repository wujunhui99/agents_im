package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RevokeAgentCredentialLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRevokeAgentCredentialLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokeAgentCredentialLogic {
	return &RevokeAgentCredentialLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RevokeAgentCredential 撤销 Agent 的 client 凭证（幂等）。调用者必须是该 Agent
// 本身或 admin。
func (l *RevokeAgentCredentialLogic) RevokeAgentCredential(in *auth.RevokeAgentCredentialRequest) (*auth.RevokeAgentCredentialResponse, error) {
	target, _, err := resolveCredentialTarget(l.ctx, l.svcCtx, in.GetActorId(), in.GetAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	revoked, err := l.svcCtx.AgentCredentials.RevokeCredential(l.ctx, target.UserId)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicID := target.PublicUserId
	if publicID == "" {
		publicID = target.UserId
	}
	if !revoked {
		// 已经是撤销状态：幂等成功。
		return &auth.RevokeAgentCredentialResponse{AccountId: publicID, ClientId: publicID, Revoked: false}, nil
	}
	return &auth.RevokeAgentCredentialResponse{AccountId: publicID, ClientId: publicID, Revoked: true}, nil
}
