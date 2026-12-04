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

func ListOrganizationsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ListOrganizationsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		// 当前组织上下文也可用 X-Org-ID 传递；它只是查询过滤，不写进 JWT。
		if req.OrgID == "" {
			req.OrgID = r.Header.Get("X-Org-ID")
		}
		l := organizations.NewListOrganizationsLogic(r.Context(), svcCtx)
		resp, err := l.ListOrganizations(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
