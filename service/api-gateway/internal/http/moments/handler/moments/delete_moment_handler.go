// Code scaffolded by goctl. Safe to edit.

package moments

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/logic/moments"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// DeleteMomentHandler 是 delete moment handler 的 handler；业务校验与跨域聚合在 logic 层。
func DeleteMomentHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MomentPathReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := moments.NewDeleteMomentLogic(r.Context(), svcCtx)
		resp, err := l.DeleteMoment(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
