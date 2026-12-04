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

type AgentCredentialLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAgentCredentialLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AgentCredentialLogic {
	return &AgentCredentialLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Rotate 轮换调用者（或 admin 指定的 Agent）的 client_secret。
func (l *AgentCredentialLogic) Rotate(req *types.AgentCredentialRotateReq) (*types.AgentCredentialRotateResp, error) {
	actorID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.AgentAuthRPC.RotateAgentCredential(l.ctx, &authpb.RotateAgentCredentialRequest{
		ActorId:   actorID,
		AccountId: req.AccountID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentCredentialRotateResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentCredentialRotateData{
			AccountID:    publicOrInternal(result.GetPublicUserId(), result.GetAccountId()),
			ClientID:     result.GetClientId(),
			ClientSecret: result.GetClientSecret(),
			Scopes:       result.GetScopes(),
		},
	}, nil
}

// Revoke 撤销调用者（或 admin 指定的 Agent）的 client 凭证。
func (l *AgentCredentialLogic) Revoke(req *types.AgentCredentialRevokeReq) (*types.AgentCredentialRevokeResp, error) {
	actorID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.AgentAuthRPC.RevokeAgentCredential(l.ctx, &authpb.RevokeAgentCredentialRequest{
		ActorId:   actorID,
		AccountId: req.AccountID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.AgentCredentialRevokeResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AgentCredentialRevokeData{
			AccountID: publicOrInternal(result.GetAccountId(), result.GetClientId()),
			ClientID:  result.GetClientId(),
			Revoked:   result.GetRevoked(),
		},
	}, nil
}
