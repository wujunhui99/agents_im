// Package httpapi assembles the admin domain HTTP surface hosted inside the
// admin service: a static route table (routes.yaml) compiled by pkg/domainhttp
// plus the moved admin BFF handlers. The edge api-gateway enforces auth and
// admin roles; pkg/domainhttp restores the gateway-injected identity headers and
// every handler is additionally gated on the caller's admin account type
// (defense in depth if an edge route loses its role restriction).
package httpapi

import (
	_ "embed"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	handler "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/handler/admin"
	adminsvc "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
)

//go:embed routes.yaml
var routesYAML []byte

// NewHandler registers the admin handlers and compiles the embedded route table.
// A missing handler name or invalid route fails at startup instead of serving 404s.
// Every handler is wrapped with the admin-account gate after domainhttp restores
// the trusted identity headers, so anonymous/non-admin callers fail closed even
// if they reach the service directly.
func NewHandler(svcCtx *adminsvc.ServiceContext) (http.Handler, error) {
	rawHandlers := map[string]http.HandlerFunc{
		"admin.dashboard":                 handler.DashboardHandler(svcCtx),
		"admin.get_conversation_messages": handler.GetConversationMessagesHandler(svcCtx),
		"admin.search_users":              handler.SearchUsersHandler(svcCtx),
		"admin.get_user":                  handler.GetUserHandler(svcCtx),
		"admin.get_user_friends":          handler.GetUserFriendsHandler(svcCtx),
		"admin.create_test_account":       handler.CreateTestAccountHandler(svcCtx),
		"admin.get_user_conversations":    handler.GetUserConversationsHandler(svcCtx),
		"admin.list_feedback":             handler.ListFeedbackHandler(svcCtx),
		"admin.get_feedback":              handler.GetFeedbackHandler(svcCtx),
		"admin.update_feedback":           handler.UpdateFeedbackHandler(svcCtx),
		"admin.list_configmaps":           handler.ListConfigMapsHandler(svcCtx),
		"admin.get_configmap":             handler.GetConfigMapHandler(svcCtx),
		"admin.list_secrets":              handler.ListSecretsHandler(svcCtx),
		"admin.get_secret":                handler.GetSecretHandler(svcCtx),
	}
	var adminRPC adminclient.Admin
	if svcCtx != nil {
		adminRPC = svcCtx.AdminRPC
	}
	handlers := make(map[string]http.HandlerFunc, len(rawHandlers))
	for name, fn := range rawHandlers {
		handlers[name] = adminsvc.AdminAccountGate(adminRPC, fn)
	}
	return domainhttp.NewHandler("admin", routesYAML, handlers)
}

// NewMux adds the process-liveness probe in front of the domain handler.
func NewMux(serviceName string, svcCtx *adminsvc.ServiceContext) (http.Handler, error) {
	domainHandler, err := NewHandler(svcCtx)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.LivenessHandler(serviceName))
	mux.Handle("/", domainHandler)
	return mux, nil
}
