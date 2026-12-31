package auth

import (
	"net/http"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// LoginReviewerHandler serves the env-gated reviewer test-account password
// login (issue #796). On success it writes the same shared SSO session cookie
// as the email-code login handler so /oauth/authorize works without another
// login. Only a test-account response can reach this point.
func LoginReviewerHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ReviewerLoginReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
		l := auth.NewLoginReviewerLogic(ctx, svcCtx)
		resp, err := l.LoginReviewer(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		// 与邮箱验证码登录相同：把同一 JWT 写入共享 SSO cookie，供 /oauth/authorize 使用。
		gatewayauth.SetSessionToken(w, resp.Data.Token, parseSessionExpiry(resp.Data.ExpiresAt))
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
