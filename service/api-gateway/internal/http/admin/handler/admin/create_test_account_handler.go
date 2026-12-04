// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package admin

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/logic/admin"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func CreateTestAccountHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminTestAccountCreateReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := admin.NewCreateTestAccountLogic(r.Context(), svcCtx)
		resp, err := l.CreateTestAccount(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
