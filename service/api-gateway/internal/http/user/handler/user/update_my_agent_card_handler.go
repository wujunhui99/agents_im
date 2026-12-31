package user

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/logic/user"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func UpdateMyAgentCardHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateMyAgentCardReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := user.NewUpdateMyAgentCardLogic(r.Context(), svcCtx)
		resp, err := l.UpdateMyAgentCard(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
