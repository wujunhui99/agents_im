// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package auth

import (
	"net/http"
	"time"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func LoginWithEmailCodeHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginWithEmailCodeReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := auth.NewLoginWithEmailCodeLogic(r.Context(), svcCtx)
		resp, err := l.LoginWithEmailCode(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		// 同一 JWT 同时写入 host-only HttpOnly cookie，供 /oauth/authorize
		// 浏览器会话使用。
		gatewayauth.SetSessionToken(w, resp.Data.Token, parseSessionExpiry(resp.Data.ExpiresAt))
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// parseSessionExpiry converts the RFC3339 expires_at returned by identity-rpc.
// An unparsable/empty value falls back to a browser-session cookie; the JWT exp
// remains the real deadline.
func parseSessionExpiry(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	expiry, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return expiry
}
