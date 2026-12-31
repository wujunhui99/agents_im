package auth

import (
	"net/http"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// SessionHandler returns the session carried by the shared HttpOnly cookie.
func SessionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := gatewayauth.SessionTokenFromRequest(r)
		resp, err := auth.NewSessionLogic(r.Context(), svcCtx).Session(raw)
		if err != nil {
			if raw != "" {
				gatewayauth.ClearSessionToken(w)
			}
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
