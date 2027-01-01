package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// SessionHandler returns the session carried by the shared HttpOnly cookie, or
// validates an explicit Authorization Bearer session token and synchronizes the
// shared cookies. The bearer path lets a browser with an existing localStorage
// session repair its shared cookie before returning to /oauth/authorize.
func SessionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawCookie := gatewayauth.SessionTokenFromRequest(r)
		rawBearer := gatewayauth.BearerToken(r.Header.Get("Authorization"))
		raw := rawCookie
		fromCookie := rawCookie != ""
		if rawBearer != "" {
			raw = rawBearer
			fromCookie = false
		}
		resp, err := auth.NewSessionLogic(r.Context(), svcCtx).Session(raw)
		if err != nil {
			// Only an authentication-invalid credential invalidates the shared
			// cookie. Transient/config/RPC failures (5xx) must leave both origins
			// signed in instead of falsely logging everyone out.
			if fromCookie && raw != "" && isAuthenticationInvalidError(err) {
				gatewayauth.ClearSessionToken(w)
			}
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if rawBearer != "" && resp != nil {
			expiresAt := time.Time{}
			if value := resp.Data.ExpiresAt; value != "" {
				if parsed, parseErr := time.Parse(time.RFC3339, value); parseErr == nil {
					expiresAt = parsed
				}
			}
			gatewayauth.SetSessionToken(w, rawBearer, expiresAt)
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// isAuthenticationInvalidError reports whether the session lookup failure means
// the presented credential itself is invalid (expired/revoked/invalid token or a
// non-human session). ServiceUnavailable, Internal and any other error keep the
// shared cookies intact so a transient failure cannot sign both origins out.
func isAuthenticationInvalidError(err error) bool {
	var appErr *apperror.Error
	if errors.As(err, &appErr) {
		return appErr.Code == apperror.CodeUnauthenticated
	}
	return false
}
