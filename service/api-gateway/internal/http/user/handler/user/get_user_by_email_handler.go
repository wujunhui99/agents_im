// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package user

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/logic/user"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func GetUserByEmailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetUserByEmailReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := user.NewGetUserByEmailLogic(r.Context(), svcCtx)
		resp, err := l.GetUserByEmail(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
