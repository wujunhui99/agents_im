package user

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/logic/user"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func RenameMyAgentHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RenameMyAgentReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := user.NewRenameMyAgentLogic(r.Context(), svcCtx)
		resp, err := l.RenameMyAgent(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
