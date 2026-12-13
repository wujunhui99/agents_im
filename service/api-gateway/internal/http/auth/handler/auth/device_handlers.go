// Login-device HTTP handlers. Every account id and session id is derived from
// the authenticated request; the body only carries the optional keep_current
// flag for "sign out everywhere".
package auth

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/logic/auth"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListDevicesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientUserAgent(auth.WithClientIP(r.Context(), auth.RequestClientIP(r)), r.UserAgent())
		resp, err := auth.NewListDevicesLogic(ctx, svcCtx).ListDevices()
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		httpx.OkJsonCtx(ctx, w, resp)
	}
}

func RevokeDeviceHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeviceRevokeReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := auth.NewRevokeDeviceLogic(r.Context(), svcCtx).RevokeDevice(req.DeviceID)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func LogoutAllHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LogoutAllReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := auth.NewLogoutAllLogic(r.Context(), svcCtx).LogoutAll(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
