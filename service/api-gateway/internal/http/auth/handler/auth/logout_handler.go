package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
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
		raw := gatewayauth.BearerToken(r.Header.Get("Authorization"))
		if raw == "" {
			raw = gatewayauth.SessionTokenFromRequest(r)
		}
		err := auth.NewLogoutLogic(r.Context(), svcCtx).Logout(raw)
		gatewayauth.ClearSessionToken(w)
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
