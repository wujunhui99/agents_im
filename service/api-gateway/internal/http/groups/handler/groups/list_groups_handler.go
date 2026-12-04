// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package groups

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/logic/groups"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListGroupsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ListGroupsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		// 当前组织上下文既可用 ?org_id= 也可用 X-Org-ID header；只影响查询范围。
		if req.OrgID == "" {
			req.OrgID = r.Header.Get("X-Org-ID")
		}

		l := groups.NewListGroupsLogic(r.Context(), svcCtx)
		resp, err := l.ListGroups(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
