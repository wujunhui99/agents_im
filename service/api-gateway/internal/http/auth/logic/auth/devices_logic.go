package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/useragent"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// ListDevicesLogic lists the caller's active login sessions. Sessions live in the
// shared Redis session store, the same source of truth the gateway and
// msg-gateway use to accept a token, so revoking one is rejected on its next
// request.
type ListDevicesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListDevicesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListDevicesLogic {
	return &ListDevicesLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *ListDevicesLogic) ListDevices() (*types.DeviceListResp, error) {
	userID, err := requireUserID(l.ctx)
	if err != nil {
		return nil, err
	}
	store, err := requireSessionStore(l.svcCtx)
	if err != nil {
		return nil, err
	}
	sessions, err := store.List(l.ctx, userID)
	if err != nil {
		return nil, sessionError(err)
	}
	currentJTI := currentSessionID(l.ctx)
	now := time.Now().UTC()
	devices := make([]types.DeviceSessionData, 0, len(sessions)+1)
	currentListed := false
	for _, session := range sessions {
		current := session.JTI == currentJTI
		if current {
			currentListed = true
		}
		devices = append(devices, deviceData(session, current))
	}
	// Compatibility: tokens issued before per-session records existed are still
	// valid through the legacy alias but have no stored metadata. Show the live
	// request as the current entry instead of hiding the device the user is on.
	if !currentListed && currentJTI != "" {
		devices = append([]types.DeviceSessionData{{
			ID:         currentJTI,
			Device:     claimString(l.ctx, gatewayauth.DeviceClaim),
			DeviceName: useragent.Describe(clientUserAgent(l.ctx)),
			IP:         clientIP(l.ctx),
			UserAgent:  clientUserAgent(l.ctx),
			Current:    true,
			LastSeenAt: now.Format(time.RFC3339),
		}}, devices...)
	}
	return &types.DeviceListResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.DeviceListData{
			Total:   len(devices),
			Devices: devices,
		},
	}, nil
}

// RevokeDeviceLogic revokes one of the caller's sessions. A jti that belongs to
// another account is reported as 404, never 403, so the endpoint cannot be used
// to probe session ids.
type RevokeDeviceLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRevokeDeviceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RevokeDeviceLogic {
	return &RevokeDeviceLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *RevokeDeviceLogic) RevokeDevice(sessionID string) (*types.DeviceRevokeResp, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, apperror.InvalidArgument("session id is required")
	}
	userID, err := requireUserID(l.ctx)
	if err != nil {
		return nil, err
	}
	store, err := requireSessionStore(l.svcCtx)
	if err != nil {
		return nil, err
	}
	if err := store.Revoke(l.ctx, userID, sessionID); err != nil {
		return nil, sessionError(err)
	}
	return &types.DeviceRevokeResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.DeviceRevokeData{
			ID:      sessionID,
			Revoked: true,
		},
	}, nil
}

// LogoutAllLogic revokes every session of the caller (or every session except
// the current one when keep_current=true).
type LogoutAllLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLogoutAllLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LogoutAllLogic {
	return &LogoutAllLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func (l *LogoutAllLogic) LogoutAll(req *types.LogoutAllReq) (*types.LogoutAllResp, error) {
	if req == nil {
		req = &types.LogoutAllReq{}
	}
	userID, err := requireUserID(l.ctx)
	if err != nil {
		return nil, err
	}
	store, err := requireSessionStore(l.svcCtx)
	if err != nil {
		return nil, err
	}
	keepJTI := ""
	if req.KeepCurrent {
		keepJTI = currentSessionID(l.ctx)
	}
	revoked, err := store.RevokeAll(l.ctx, userID, keepJTI)
	if err != nil {
		return nil, sessionError(err)
	}
	return &types.LogoutAllResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.LogoutAllData{
			RevokedCount: revoked,
			KeptCurrent:  keepJTI != "",
		},
	}, nil
}

// requireUserID returns the authenticated account id. The route table requires
// auth, so a missing claim means the middleware was bypassed and the request
// must not be treated as anonymous.
func requireUserID(ctx context.Context) (string, error) {
	userID, err := ctxuser.UserID(ctx)
	if err != nil || strings.TrimSpace(userID) == "" {
		return "", apperror.Unauthenticated("authenticated user is required")
	}
	return userID, nil
}

func requireSessionStore(svcCtx *svc.ServiceContext) (middleware.SessionStore, error) {
	if svcCtx == nil || svcCtx.Sessions == nil {
		return nil, apperror.Internal("session store is not configured")
	}
	return svcCtx.Sessions, nil
}

func currentSessionID(ctx context.Context) string {
	return claimString(ctx, gatewayauth.SessionIDClaim)
}

func claimString(ctx context.Context, key string) string {
	if ctx == nil {
		return ""
	}
	raw, _ := ctx.Value(key).(string)
	return strings.TrimSpace(raw)
}

func deviceData(session middleware.Session, current bool) types.DeviceSessionData {
	data := types.DeviceSessionData{
		ID:           session.JTI,
		Device:       session.Device,
		DeviceName:   session.DeviceName,
		IP:           session.IP,
		UserAgent:    session.UserAgent,
		AuthProvider: session.AuthProvider,
		Current:      current,
	}
	if !session.CreatedAt.IsZero() {
		data.CreatedAt = session.CreatedAt.UTC().Format(time.RFC3339)
	}
	if !session.LastSeenAt.IsZero() {
		data.LastSeenAt = session.LastSeenAt.UTC().Format(time.RFC3339)
	}
	return data
}

// sessionError maps store errors onto the HTTP error contract. A missing jti is
// 404 (not 403) so callers cannot distinguish "not yours" from "does not exist".
func sessionError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, middleware.ErrSessionNotFound):
		return apperror.NotFound("session not found")
	default:
		return err
	}
}
