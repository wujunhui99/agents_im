package friends

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/logic/friends"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ApproveAgentFriendRequestHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DecideAgentFriendRequestReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := friends.NewApproveAgentFriendRequestLogic(r.Context(), svcCtx)
		resp, err := l.Decide(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
