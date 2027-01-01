package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// LogoutHandler revokes the active session and clears the shared SSO cookies.
// It is a same-origin-only POST; the Origin/Fetch-Metadata check complements the
// SameSite=Lax cookie so a cross-site form cannot force a logout.
func LogoutHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !gatewayauth.SameOriginRequest(r) {
			httpx.ErrorCtx(r.Context(), w, apperror.Forbidden("cross-origin logout is not allowed"))
			return
		}
		bearer := gatewayauth.BearerToken(r.Header.Get("Authorization"))
		raw := bearer
		fromSharedCookie := false
		if raw == "" {
			raw = gatewayauth.SessionTokenFromRequest(r)
			fromSharedCookie = raw != ""
		}
		err := auth.NewLogoutLogic(r.Context(), svcCtx).Logout(raw)
		// Console-slot tokens (device "console") revoke only their own session and
		// must leave the shared agtim.io/mail cookies untouched.
		if shouldClearSharedSessionCookies(svcCtx, raw, fromSharedCookie) {
			gatewayauth.ClearSessionToken(w)
		}
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, &types.LogoutResp{
			Code:    string(apperror.CodeOK),
			Message: "ok",
			Data:    types.LogoutData{LoggedOut: true},
		})
	}
}

// shouldClearSharedSessionCookies clears the shared .agtim.io cookies only when
// the request authenticated via the shared cookie itself or via a token from the
// shared browser ("web") device slot.
func shouldClearSharedSessionCookies(svcCtx *svc.ServiceContext, raw string, fromSharedCookie bool) bool {
	if raw == "" {
		return false
	}
	if fromSharedCookie {
		return true
	}
	if svcCtx == nil || svcCtx.SessionManager == nil {
		return false
	}
	claims, err := svcCtx.SessionManager.ValidateToken(raw)
	if err != nil {
		return false
	}
	return claims.Device == SharedBrowserDevice
}
