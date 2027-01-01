package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/kube"
	adminsvc "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc"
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

type fakeAdminRPC struct {
	adminclient.Admin
	accountType   string
	err           error
	lastAccountID string
}

func (f *fakeAdminRPC) GetUserDetail(_ context.Context, in *adminpb.UserDetailRequest, _ ...grpc.CallOption) (*adminpb.UserDetailResponse, error) {
	f.lastAccountID = in.GetAccountId()
	if f.err != nil {
		return nil, f.err
	}
	return &adminpb.UserDetailResponse{User: &adminpb.AdminUser{
		AccountId:   in.GetAccountId(),
		AccountType: f.accountType,
	}}, nil
}

func TestMain(m *testing.M) {
	// Mirror the admin service's shared error renderer so auth failures keep
	// the documented HTTP statuses and {code,message} envelopes.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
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
	adminRPC := &fakeAdminRPC{accountType: "admin"}
	svcCtx := &adminsvc.ServiceContext{
		ConfigReader: &fakeReader{
			configMaps: []kube.ConfigMapSummary{{Name: "agents-im-config", KeyCount: 1, CreatedAt: time.Unix(1, 0)}},
			configMap:  kube.ConfigMapDetail{Name: "agents-im-config", Namespace: kube.Namespace, Entries: []kube.ConfigMapEntry{{Key: "A", Value: "b"}}},
		},
		ConfigAudit: audit.NewRecorderTo(&auditLog),
		AdminRPC:    adminRPC,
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
	if adminRPC.lastAccountID != "admin-1" {
		t.Fatalf("admin gate looked up account %q, want admin-1", adminRPC.lastAccountID)
	}
	if !strings.Contains(auditLog.String(), `"admin_user":"admin-1"`) {
		t.Fatalf("trusted identity header was not restored: %s", auditLog.String())
	}

	detailReq := httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps/agents-im-config", nil)
	detailReq.Header.Set("X-Agents-User-Id", "admin-1")
	detail := httptest.NewRecorder()
	handler.ServeHTTP(detail, detailReq)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"name":"agents-im-config"`) {
		t.Fatalf("param route status=%d body=%s", detail.Code, detail.Body.String())
	}

	oldPath := httptest.NewRecorder()
	handler.ServeHTTP(oldPath, httptest.NewRequest(http.MethodGet, "/admin/config/configmaps", nil))
	if oldPath.Code != http.StatusNotFound {
		t.Fatalf("old path status=%d, want 404", oldPath.Code)
	}

	writeReq := httptest.NewRequest(http.MethodPost, "/c/admin/config/configmaps", nil)
	writeReq.Header.Set("X-Agents-User-Id", "admin-1")
	write := httptest.NewRecorder()
	handler.ServeHTTP(write, writeReq)
	if write.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST configmaps status=%d, want 405", write.Code)
	}
}

func TestAdminDomainHandlerRejectsAnonymousAndNonAdmin(t *testing.T) {
	adminRPC := &fakeAdminRPC{accountType: "user"}
	svcCtx := &adminsvc.ServiceContext{
		ConfigReader: &fakeReader{},
		AdminRPC:     adminRPC,
	}
	handler, err := NewMux("admin", svcCtx)
	if err != nil {
		t.Fatalf("build mux: %v", err)
	}

	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/c/admin/dashboard", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d body=%s, want 401", anonymous.Code, anonymous.Body.String())
	}

	spoofed := httptest.NewRequest(http.MethodGet, "/c/admin/dashboard", nil)
	spoofed.Header.Set("X-Agents-Account-Type", "admin")
	spoofedResp := httptest.NewRecorder()
	handler.ServeHTTP(spoofedResp, spoofed)
	if spoofedResp.Code != http.StatusUnauthorized {
		t.Fatalf("identity headers without user id status=%d, want 401", spoofedResp.Code)
	}

	nonAdmin := httptest.NewRequest(http.MethodGet, "/c/admin/dashboard", nil)
	nonAdmin.Header.Set("X-Agents-User-Id", "user-1")
	nonAdminResp := httptest.NewRecorder()
	handler.ServeHTTP(nonAdminResp, nonAdmin)
	if nonAdminResp.Code != http.StatusForbidden {
		t.Fatalf("non-admin status=%d body=%s, want 403", nonAdminResp.Code, nonAdminResp.Body.String())
	}
	if adminRPC.lastAccountID != "user-1" {
		t.Fatalf("admin gate looked up account %q, want user-1", adminRPC.lastAccountID)
	}

	adminRPC.accountType = "admin"
	adminReq := httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps", nil)
	adminReq.Header.Set("X-Agents-User-Id", "admin-1")
	adminResp := httptest.NewRecorder()
	handler.ServeHTTP(adminResp, adminReq)
	if adminResp.Code != http.StatusOK {
		t.Fatalf("admin status=%d body=%s, want 200", adminResp.Code, adminResp.Body.String())
	}
}

func TestAdminDomainHandlerFailsClosedWithoutAdminRPC(t *testing.T) {
	handler, err := NewMux("admin", &adminsvc.ServiceContext{ConfigReader: &fakeReader{}})
	if err != nil {
		t.Fatalf("build mux: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps", nil)
	req.Header.Set("X-Agents-User-Id", "admin-1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing admin rpc status=%d body=%s, want 503", rec.Code, rec.Body.String())
	}
}
