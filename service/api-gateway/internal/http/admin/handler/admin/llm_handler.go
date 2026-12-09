// Hand-written handlers for the Admin LLM manager and token statistics.
//
// Security: handlers never log or echo request bodies. The API key is passed
// straight from the decoded request to the Kubernetes writer; only the created
// provider (with keyMasked) is returned.

package admin

import (
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/logic/admin"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListLLMProvidersHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := admin.NewLLMLogic(r.Context(), svcCtx)
		resp, err := l.ListProviders(&types.AdminLLMProviderListReq{})
		recordConfigAudit(r, svcCtx, "list", "llm_providers", "", err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func CreateLLMProviderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminLLMProviderCreateReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, apperror.InvalidArgument("invalid provider body"))
			return
		}
		l := admin.NewLLMLogic(r.Context(), svcCtx)
		resp, err := l.CreateProvider(&req)
		// Audit the provider id only; never the API key.
		recordConfigAudit(r, svcCtx, "create", "llm_providers", req.ID, err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func UpdateLLMProviderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminLLMProviderUpdateReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, apperror.InvalidArgument("invalid provider body"))
			return
		}
		l := admin.NewLLMLogic(r.Context(), svcCtx)
		resp, err := l.UpdateProvider(&req)
		recordConfigAudit(r, svcCtx, "update", "llm_providers", req.ID, err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// ListLLMModelsHandler probes GET {baseUrl}/models with the submitted key. The
// body is parsed into memory only; it is never logged by this handler.
func ListLLMModelsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminLLMModelsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, apperror.InvalidArgument("invalid model discovery body"))
			return
		}
		l := admin.NewLLMLogic(r.Context(), svcCtx)
		resp, err := l.ListModels(&req)
		recordConfigAudit(r, svcCtx, "probe", "llm_provider_models", "", err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func LLMTokenStatsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminLLMTokenStatsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, apperror.InvalidArgument("invalid token stats query"))
			return
		}
		l := admin.NewLLMLogic(r.Context(), svcCtx)
		resp, err := l.TokenStats(&req)
		recordConfigAudit(r, svcCtx, "stats", "llm_token_stats", req.GroupBy, err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
