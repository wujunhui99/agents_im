// Passkey / WebAuthn HTTP handlers。account_id 一律由鉴权中间件注入的 JWT 决定，
// 客户端只能提交 ceremony_id 与 WebAuthn response JSON。
package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func PasskeyLoginBeginHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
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
		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
		resp, err := auth.NewPasskeyLoginFinishLogic(ctx, svcCtx).PasskeyLoginFinish(&req)
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		// 仅共享浏览器槽位（device=web）的 passkey 登录写入共享 SSO cookie。
		setSharedSessionTokenForDevice(w, req.Device, resp.Data.Token, parseSessionExpiry(resp.Data.ExpiresAt))
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func PasskeyRegistrationBeginHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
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
		ctx := auth.WithClientIP(r.Context(), auth.RequestClientIP(r))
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
