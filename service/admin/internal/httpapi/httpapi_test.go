package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/kube"
	adminsvc "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
)

type fakeReader struct {
	configMaps []kube.ConfigMapSummary
	configMap  kube.ConfigMapDetail
}

func (f *fakeReader) ListConfigMaps(context.Context) ([]kube.ConfigMapSummary, error) {
	return f.configMaps, nil
}

func (f *fakeReader) GetConfigMap(_ context.Context, name string) (kube.ConfigMapDetail, error) {
	detail := f.configMap
	if detail.Name == "" {
		detail.Name = name
	}
	return detail, nil
}

func (f *fakeReader) ListSecrets(context.Context) ([]kube.SecretSummary, error) { return nil, nil }

func (f *fakeReader) GetSecret(context.Context, string) (kube.SecretDetail, error) {
	return kube.SecretDetail{}, nil
}

func TestRoutesMatchGatewayContract(t *testing.T) {
	cfg, err := httproute.Parse(routesYAML)
	if err != nil {
		t.Fatalf("parse embedded routes: %v", err)
	}
	if cfg.Version != httproute.Version {
		t.Fatalf("version = %d, want %d", cfg.Version, httproute.Version)
	}
	if cfg.Defaults.Auth.Required == nil || *cfg.Defaults.Auth.Required {
		t.Fatalf("defaults.auth = %+v, want public", cfg.Defaults.Auth)
	}
	want := []struct{ id, method, path, handler string }{
		{"admin-dashboard", http.MethodGet, "/c/admin/dashboard", "admin.dashboard"},
		{"admin-conversation-messages", http.MethodGet, "/c/admin/conversations/:conversation_id/messages", "admin.get_conversation_messages"},
		{"admin-search-users", http.MethodGet, "/c/admin/users", "admin.search_users"},
		{"admin-get-user", http.MethodGet, "/c/admin/users/:account_id", "admin.get_user"},
		{"admin-user-friends", http.MethodGet, "/c/admin/users/:account_id/friends", "admin.get_user_friends"},
		{"admin-create-test-account", http.MethodPost, "/c/admin/test-accounts", "admin.create_test_account"},
		{"admin-user-conversations", http.MethodGet, "/c/admin/users/:account_id/conversations", "admin.get_user_conversations"},
		{"admin-feedback-list", http.MethodGet, "/c/admin/feedback", "admin.list_feedback"},
		{"admin-feedback-get", http.MethodGet, "/c/admin/feedback/:feedback_id", "admin.get_feedback"},
		{"admin-feedback-update", http.MethodPatch, "/c/admin/feedback/:feedback_id", "admin.update_feedback"},
		{"admin-config-list-configmaps", http.MethodGet, "/c/admin/config/configmaps", "admin.list_configmaps"},
		{"admin-config-get-configmap", http.MethodGet, "/c/admin/config/configmaps/:name", "admin.get_configmap"},
		{"admin-config-list-secrets", http.MethodGet, "/c/admin/config/secrets", "admin.list_secrets"},
		{"admin-config-get-secret", http.MethodGet, "/c/admin/config/secrets/:name", "admin.get_secret"},
	}
	if len(cfg.Routes) != len(want) {
		t.Fatalf("route count = %d, want %d", len(cfg.Routes), len(want))
	}
	byID := make(map[string]httproute.RouteConfig, len(cfg.Routes))
	for _, route := range cfg.Routes {
		byID[route.ID] = route
	}
	for _, expected := range want {
		route, ok := byID[expected.id]
		if !ok {
			t.Fatalf("route %s missing", expected.id)
		}
		if route.Method != expected.method || route.Path != expected.path || route.Handler != expected.handler || route.Kind != httproute.KindHandler {
			t.Fatalf("route %s = %+v, want %+v", expected.id, route, expected)
		}
		if route.Auth.Required != nil || len(route.Auth.Roles) != 0 || route.RateLimit != nil || route.Upstream != nil {
			t.Fatalf("route %s must stay public and rate-limit free: %+v", expected.id, route)
		}
	}
	if _, err := NewHandler(nil); err != nil {
		t.Fatalf("handler registry does not match routes: %v", err)
	}
}

func TestNewMuxServesNewPathsAndHealthz(t *testing.T) {
	var auditLog bytes.Buffer
	svcCtx := &adminsvc.ServiceContext{
		ConfigReader: &fakeReader{
			configMaps: []kube.ConfigMapSummary{{Name: "agents-im-config", KeyCount: 1, CreatedAt: time.Unix(1, 0)}},
			configMap:  kube.ConfigMapDetail{Name: "agents-im-config", Namespace: kube.Namespace, Entries: []kube.ConfigMapEntry{{Key: "A", Value: "b"}}},
		},
		ConfigAudit: audit.NewRecorderTo(&auditLog),
	}
	handler, err := NewMux("admin", svcCtx)
	if err != nil {
		t.Fatalf("build mux: %v", err)
	}

	probe := httptest.NewRecorder()
	handler.ServeHTTP(probe, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if probe.Code != http.StatusOK || !strings.Contains(probe.Body.String(), `"status":"ok"`) {
		t.Fatalf("healthz status=%d body=%s", probe.Code, probe.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps", nil)
	listReq.Header.Set("X-Agents-User-Id", "admin-1")
	list := httptest.NewRecorder()
	handler.ServeHTTP(list, listReq)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"code":"OK"`) {
		t.Fatalf("new path status=%d body=%s", list.Code, list.Body.String())
	}
	if !strings.Contains(auditLog.String(), `"admin_user":"admin-1"`) {
		t.Fatalf("trusted identity header was not restored: %s", auditLog.String())
	}

	detail := httptest.NewRecorder()
	handler.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps/agents-im-config", nil))
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"name":"agents-im-config"`) {
		t.Fatalf("param route status=%d body=%s", detail.Code, detail.Body.String())
	}

	oldPath := httptest.NewRecorder()
	handler.ServeHTTP(oldPath, httptest.NewRequest(http.MethodGet, "/admin/config/configmaps", nil))
	if oldPath.Code != http.StatusNotFound {
		t.Fatalf("old path status=%d, want 404", oldPath.Code)
	}

	write := httptest.NewRecorder()
	handler.ServeHTTP(write, httptest.NewRequest(http.MethodPost, "/c/admin/config/configmaps", nil))
	if write.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST configmaps status=%d, want 405", write.Code)
	}
}
