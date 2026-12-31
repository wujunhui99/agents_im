// Code scaffolded by goctl. Safe to edit.

package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// LoginAdminWithPasswordHandler serves the administrator-only password login.
// Unlike the OAuth/email-code handlers it deliberately does NOT set the shared
// agtim.io SSO cookie: the standalone console keeps and sends its own token.
func LoginAdminWithPasswordHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
		l := auth.NewLoginAdminWithPasswordLogic(ctx, svcCtx)
		resp, err := l.LoginAdminWithPassword(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
