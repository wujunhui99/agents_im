package organizations

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/logic/organizations"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListOrganizationAgentsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ListOrganizationAgentsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := organizations.NewListOrganizationAgentsLogic(r.Context(), svcCtx)
		resp, err := l.ListOrganizationAgents(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
