// Hand-written handlers for the Admin payment router control (static provider
// switch). Provider credentials stay in the BFF's secrets; these handlers only
// read/update the non-secret router ConfigMap.

package admin

import (
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/logic/admin"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func GetPaymentRouterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := admin.NewPaymentRouterLogic(r.Context(), svcCtx)
		resp, err := l.Get(&types.AdminPaymentRouterReq{})
		recordConfigAudit(r, svcCtx, "get", "payment_router", "", err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func UpdatePaymentRouterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminPaymentRouterUpdateReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, apperror.InvalidArgument("invalid payment router body"))
			return
		}
		l := admin.NewPaymentRouterLogic(r.Context(), svcCtx)
		resp, err := l.Update(&req)
		recordConfigAudit(r, svcCtx, "update", "payment_router", strings.ToLower(strings.TrimSpace(req.Provider)), err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
