// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package msg

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/logic/msg"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func MarkConversationAsReadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MarkConversationAsReadReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := msg.NewMarkConversationAsReadLogic(r.Context(), svcCtx)
		resp, err := l.MarkConversationAsRead(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
