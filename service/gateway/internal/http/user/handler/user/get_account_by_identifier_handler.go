// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package user

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/gateway/internal/http/user/logic/user"
	"github.com/wujunhui99/agents_im/service/gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/gateway/internal/http/user/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func GetAccountByIdentifierHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetUserByIdentifierReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := user.NewGetAccountByIdentifierLogic(r.Context(), svcCtx)
		resp, err := l.GetAccountByIdentifier(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
