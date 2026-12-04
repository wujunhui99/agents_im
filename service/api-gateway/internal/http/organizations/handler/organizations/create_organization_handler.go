// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package organizations

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/logic/organizations"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func CreateOrganizationHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateOrganizationReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := organizations.NewCreateOrganizationLogic(r.Context(), svcCtx)
		resp, err := l.CreateOrganization(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
