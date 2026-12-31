package auth

import (
	"net/http"
	"time"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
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
			if fromCookie && raw != "" {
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
