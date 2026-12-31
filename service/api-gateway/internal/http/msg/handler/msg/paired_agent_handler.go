package msg

import (
	"net/http"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/logic/msg"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// PairedAgentHandler returns the human's paired Agent for the main-site Agent
// mode (GET /me/paired-agent).
func PairedAgentHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := msg.NewPairedAgentLogic(r.Context(), svcCtx)
		resp, err := l.GetPairedAgent()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
