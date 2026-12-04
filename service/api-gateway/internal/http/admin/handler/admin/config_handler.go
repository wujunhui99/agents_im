// Hand-written handlers for the read-only admin config viewer.

package admin

import (
	"net"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/logic/admin"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListConfigMapsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := admin.NewConfigLogic(r.Context(), svcCtx)
		resp, err := l.ListConfigMaps(&types.AdminConfigMapListReq{})
		recordConfigAudit(r, svcCtx, "list", "configmaps", "", err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GetConfigMapHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminConfigMapReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := admin.NewConfigLogic(r.Context(), svcCtx)
		resp, err := l.GetConfigMap(&req)
		recordConfigAudit(r, svcCtx, "get", "configmaps", req.Name, err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListSecretsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := admin.NewConfigLogic(r.Context(), svcCtx)
		resp, err := l.ListSecrets(&types.AdminSecretListReq{})
		recordConfigAudit(r, svcCtx, "list", "secrets", "", err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GetSecretHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminSecretReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := admin.NewConfigLogic(r.Context(), svcCtx)
		resp, err := l.GetSecret(&req)
		recordConfigAudit(r, svcCtx, "get", "secrets", req.Name, err)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// recordConfigAudit writes one structured access record with the authenticated
// admin user, action, resource, name, client IP and timestamp. The error field
// only carries the HTTP-safe message, never Kubernetes/Secret content.
func recordConfigAudit(r *http.Request, svcCtx *svc.ServiceContext, action, resource, name string, err error) {
	if svcCtx == nil || svcCtx.ConfigAudit == nil {
		return
	}
	userID, _ := ctxuser.UserID(r.Context())
	event := audit.Event{
		AdminUser: userID,
		Action:    action,
		Resource:  resource,
		Name:      name,
		IP:        auditClientIP(r),
		Outcome:   "ok",
	}
	if err != nil {
		event.Outcome = "error"
		event.Error = apperror.From(err).Message
	}
	svcCtx.ConfigAudit.Record(event)
}

func auditClientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		if comma := strings.IndexByte(forwarded, ','); comma >= 0 {
			forwarded = forwarded[:comma]
		}
		if ip := strings.TrimSpace(forwarded); ip != "" {
			return ip
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return realIP
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
