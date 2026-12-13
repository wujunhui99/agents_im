// Passkey / WebAuthn HTTP handlers。account_id 一律由鉴权中间件注入的 JWT 决定，
// 客户端只能提交 ceremony_id 与 WebAuthn response JSON。
package auth

import (
	"net/http"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func PasskeyLoginBeginHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientUserAgent(auth.WithClientIP(r.Context(), auth.RequestClientIP(r)), r.UserAgent())
		resp, err := auth.NewPasskeyLoginBeginLogic(ctx, svcCtx).PasskeyLoginBegin()
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func PasskeyLoginFinishHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PasskeyLoginFinishReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		ctx := auth.WithClientUserAgent(auth.WithClientIP(r.Context(), auth.RequestClientIP(r)), r.UserAgent())
		resp, err := auth.NewPasskeyLoginFinishLogic(ctx, svcCtx).PasskeyLoginFinish(&req)
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		// 与密码登录一致：同一 JWT 写入 host-only HttpOnly cookie，供
		// /oauth/authorize 浏览器会话使用。
		gatewayauth.SetSessionToken(w, resp.Data.Token, parseSessionExpiry(resp.Data.ExpiresAt))
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func PasskeyRegistrationBeginHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientUserAgent(auth.WithClientIP(r.Context(), auth.RequestClientIP(r)), r.UserAgent())
		resp, err := auth.NewPasskeyRegistrationBeginLogic(ctx, svcCtx).PasskeyRegistrationBegin()
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func PasskeyRegistrationFinishHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PasskeyRegistrationFinishReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		ctx := auth.WithClientUserAgent(auth.WithClientIP(r.Context(), auth.RequestClientIP(r)), r.UserAgent())
		resp, err := auth.NewPasskeyRegistrationFinishLogic(ctx, svcCtx).PasskeyRegistrationFinish(&req)
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func ListPasskeysHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := auth.NewListPasskeysLogic(r.Context(), svcCtx).ListPasskeys()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func RenamePasskeyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PasskeyRenameReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := auth.NewRenamePasskeyLogic(r.Context(), svcCtx).RenamePasskey(req.PasskeyID, &req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func RevokePasskeyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PasskeyRevokeReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := auth.NewRevokePasskeyLogic(r.Context(), svcCtx).RevokePasskey(req.PasskeyID)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
