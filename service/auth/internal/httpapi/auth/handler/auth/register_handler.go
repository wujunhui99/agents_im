// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func RegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RegisterReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := auth.NewRegisterLogic(r.Context(), svcCtx)
		resp, err := l.Register(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			// Registration auto-logs in on the shared browser slot; keep mail.agtim.io
			// and /oauth/authorize signed in by writing the same shared SSO cookie
			// as the email-code login handler.
			setSharedSessionTokenForDevice(w, req.Device, resp.Data.Token, parseSessionExpiry(resp.Data.ExpiresAt))
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
