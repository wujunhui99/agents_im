package auth

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type PasskeyLoginBeginLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPasskeyLoginBeginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyLoginBeginLogic {
	return &PasskeyLoginBeginLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// PasskeyLoginBegin 匿名申请 discoverable 登录 challenge；不接收邮箱，也不自动
// 触发任何其它登录动作。
func (l *PasskeyLoginBeginLogic) PasskeyLoginBegin() (*types.PasskeyOptionsResp, error) {
	result, err := l.svcCtx.PasskeyAuth.PasskeyLoginBegin(l.ctx, &authpb.PasskeyLoginBeginRequest{
		ClientIp: clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return passkeyOptionsResponse(result.GetCeremonyId(), result.GetPublicKeyJson(), result.GetExpiresInSeconds())
}

type PasskeyLoginFinishLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPasskeyLoginFinishLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyLoginFinishLogic {
	return &PasskeyLoginFinishLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// PasskeyLoginFinish 校验 assertion；成功时复用与密码登录相同的 AuthResp/JWT。
func (l *PasskeyLoginFinishLogic) PasskeyLoginFinish(req *types.PasskeyLoginFinishReq) (*types.AuthResp, error) {
	if strings.TrimSpace(req.CeremonyID) == "" {
		return nil, apperror.InvalidArgument("ceremony_id is required")
	}
	if strings.TrimSpace(req.CredentialJSON) == "" {
		return nil, apperror.InvalidArgument("credential_json is required")
	}
	result, err := l.svcCtx.PasskeyAuth.PasskeyLoginFinish(l.ctx, &authpb.PasskeyLoginFinishRequest{
		CeremonyId:     req.CeremonyID,
		CredentialJson: req.CredentialJSON,
		Device:         defaultDevice(req.Device, clientUserAgent(l.ctx)),
		ClientIp:       clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}

type PasskeyRegistrationBeginLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPasskeyRegistrationBeginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyRegistrationBeginLogic {
	return &PasskeyRegistrationBeginLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// PasskeyRegistrationBegin 需要已登录账号；account_id 只来自 JWT。
func (l *PasskeyRegistrationBeginLogic) PasskeyRegistrationBegin() (*types.PasskeyOptionsResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.PasskeyAuth.PasskeyRegistrationBegin(l.ctx, &authpb.PasskeyRegistrationBeginRequest{
		AccountId: accountID,
		ClientIp:  clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return passkeyOptionsResponse(result.GetCeremonyId(), result.GetPublicKeyJson(), result.GetExpiresInSeconds())
}

type PasskeyRegistrationFinishLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPasskeyRegistrationFinishLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PasskeyRegistrationFinishLogic {
	return &PasskeyRegistrationFinishLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *PasskeyRegistrationFinishLogic) PasskeyRegistrationFinish(req *types.PasskeyRegistrationFinishReq) (*types.PasskeyCredentialResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.CeremonyID) == "" {
		return nil, apperror.InvalidArgument("ceremony_id is required")
	}
	if strings.TrimSpace(req.CredentialJSON) == "" {
		return nil, apperror.InvalidArgument("credential_json is required")
	}
	result, err := l.svcCtx.PasskeyAuth.PasskeyRegistrationFinish(l.ctx, &authpb.PasskeyRegistrationFinishRequest{
		AccountId:      accountID,
		CeremonyId:     req.CeremonyID,
		CredentialJson: req.CredentialJSON,
		Name:           req.Name,
		ClientIp:       clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.PasskeyCredentialResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    passkeyCredentialData(result.GetCredential()),
	}, nil
}

type ListPasskeysLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListPasskeysLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListPasskeysLogic {
	return &ListPasskeysLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *ListPasskeysLogic) ListPasskeys() (*types.PasskeyListResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.PasskeyAuth.ListPasskeys(l.ctx, &authpb.ListPasskeysRequest{AccountId: accountID})
	if err != nil {
		return nil, apiError(err)
	}
	items := make([]types.PasskeyCredentialData, 0, len(result.GetCredentials()))
	for _, credential := range result.GetCredentials() {
		items = append(items, passkeyCredentialData(credential))
	}
	return &types.PasskeyListResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.PasskeyListData{
			Credentials:            items,
			FallbackLoginAvailable: result.GetFallbackLoginAvailable(),
		},
	}, nil
}

type RenamePasskeyLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRenamePasskeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RenamePasskeyLogic {
	return &RenamePasskeyLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *RenamePasskeyLogic) RenamePasskey(passkeyID string, req *types.PasskeyRenameReq) (*types.PasskeyCredentialResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, apperror.InvalidArgument("name is required")
	}
	result, err := l.svcCtx.PasskeyAuth.RenamePasskey(l.ctx, &authpb.RenamePasskeyRequest{
		AccountId: accountID,
		PasskeyId: passkeyID,
		Name:      name,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.PasskeyCredentialResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    passkeyCredentialData(result.GetCredential()),
	}, nil
}

type RevokePasskeyLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRevokePasskeyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokePasskeyLogic {
	return &RevokePasskeyLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// RevokePasskey 撤销自己的凭证；最后一个凭证且无其它登录方式时返回
// PASSKEY_LAST_CREDENTIAL（HTTP 409）。
func (l *RevokePasskeyLogic) RevokePasskey(passkeyID string) (*types.PasskeyRevokeResp, error) {
	accountID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	result, err := l.svcCtx.PasskeyAuth.RevokePasskey(l.ctx, &authpb.RevokePasskeyRequest{
		AccountId: accountID,
		PasskeyId: passkeyID,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.PasskeyRevokeResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.PasskeyRevokeData{
			Revoked:        result.GetRevoked(),
			RemainingCount: int64(result.GetRemainingCount()),
		},
	}, nil
}

// passkeyOptionsResponse 把 identity-rpc 的 {"publicKey": {...}} 解包成前端
// SimpleWebAuthn 需要的 optionsJSON 对象。客户端不能自带 challenge。
func passkeyOptionsResponse(ceremonyID, publicKeyJSON string, expiresIn int64) (*types.PasskeyOptionsResp, error) {
	if strings.TrimSpace(ceremonyID) == "" {
		return nil, apperror.Internal("passkey ceremony is missing")
	}
	var wrapped struct {
		PublicKey json.RawMessage `json:"publicKey"`
	}
	raw := strings.TrimSpace(publicKeyJSON)
	if raw == "" {
		return nil, apperror.Internal("passkey options are missing")
	}
	if err := json.Unmarshal([]byte(raw), &wrapped); err != nil || len(wrapped.PublicKey) == 0 {
		return nil, apperror.Internal("passkey options are malformed")
	}
	return &types.PasskeyOptionsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.PasskeyOptionsData{
			CeremonyID: ceremonyID,
			PublicKey:  wrapped.PublicKey,
			ExpiresIn:  expiresIn,
		},
	}, nil
}

func passkeyCredentialData(credential *authpb.PasskeyCredential) types.PasskeyCredentialData {
	if credential == nil {
		return types.PasskeyCredentialData{}
	}
	transports := credential.GetTransports()
	if transports == nil {
		transports = []string{}
	}
	return types.PasskeyCredentialData{
		ID:             credential.GetId(),
		Name:           credential.GetName(),
		CreatedAt:      credential.GetCreatedAt(),
		LastUsedAt:     credential.GetLastUsedAt(),
		BackupEligible: credential.GetBackupEligible(),
		BackupState:    credential.GetBackupState(),
		Transports:     transports,
	}
}
