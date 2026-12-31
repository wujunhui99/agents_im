package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	"github.com/wujunhui99/agents_im/pkg/response"
	authsvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	usersvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

type expectedRoute struct {
	id      string
	method  string
	path    string
	handler string
}

func TestAuthBFFRouteTableIsPublicCompleteAndAligned(t *testing.T) {
	cfg, err := httproute.Parse(routesYAML)
	if err != nil {
		t.Fatalf("parse routes.yaml: %v", err)
	}
	if cfg.Version != httproute.Version {
		t.Fatalf("version = %d, want %d", cfg.Version, httproute.Version)
	}
	if cfg.Defaults.Auth.Required == nil || *cfg.Defaults.Auth.Required {
		t.Fatalf("defaults.auth must be public, got %+v", cfg.Defaults.Auth)
	}
	if cfg.Defaults.Timeout == nil || cfg.Defaults.Timeout.Value() != 5*time.Second {
		t.Fatalf("defaults.timeout = %v, want 5s", cfg.Defaults.Timeout)
	}
	want := []expectedRoute{
		// auth.* -> /c/auth/*.
		{"auth-register-email-code", "POST", "/c/auth/register/email-code", "auth.request_registration_email_code"},
		{"auth-register", "POST", "/c/auth/register", "auth.register"},
		{"auth-send-login-email-code", "POST", "/c/auth/login/email-code", "auth.send_login_email_code"},
		{"auth-login-with-email-code", "POST", "/c/auth/login/with-email-code", "auth.login_with_email_code"},
		{"auth-login-admin-password", "POST", "/c/auth/login/admin-password", "auth.login_admin_with_password"},
		{"auth-login-reviewer", "POST", "/c/auth/login/reviewer", "auth.login_reviewer"},
		{"auth-passkey-login-begin", "POST", "/c/auth/passkey/login/begin", "auth.passkey_login_begin"},
		{"auth-passkey-login-finish", "POST", "/c/auth/passkey/login/finish", "auth.passkey_login_finish"},
		{"auth-passkey-register-begin", "POST", "/c/auth/passkey/register/begin", "auth.passkey_register_begin"},
		{"auth-passkey-register-finish", "POST", "/c/auth/passkey/register/finish", "auth.passkey_register_finish"},
		{"auth-passkey-list", "GET", "/c/auth/passkey/credentials", "auth.passkey_list"},
		{"auth-passkey-rename", "PATCH", "/c/auth/passkey/credentials/:id", "auth.passkey_rename"},
		{"auth-passkey-revoke", "DELETE", "/c/auth/passkey/credentials/:id", "auth.passkey_revoke"},
		{"auth-validate", "POST", "/c/auth/validate", "auth.validate_token"},
		{"auth-session", "GET", "/c/auth/session", "auth.session"},
		{"auth-logout", "POST", "/c/auth/logout", "auth.logout"},
		// agent.* keep their original paths.
		{"agent-register", "POST", "/agent/auth/register", "agent.register"},
		{"agent-login", "POST", "/agent/auth/login", "agent.login"},
		{"agent-verify-email", "POST", "/agent/auth/verify-email", "agent.verify_email"},
		{"agent-resend-verification", "POST", "/agent/auth/resend-verification", "agent.resend_verification"},
		{"agent-forgot-password", "POST", "/agent/auth/forgot-password", "agent.forgot_password"},
		{"agent-reset-password", "POST", "/agent/auth/reset-password", "agent.reset_password"},
		{"agent-credential-rotate", "POST", "/agent/credentials/rotate", "agent.credential_rotate"},
		{"agent-credential-revoke", "POST", "/agent/credentials/revoke", "agent.credential_revoke"},
		// user.* -> /c/auth/*.
		{"user-get-me", "GET", "/c/auth/me", "user.get_me"},
		{"user-update-me", "PATCH", "/c/auth/me", "user.update_me"},
		{"user-update-me-avatar", "PATCH", "/c/auth/me/avatar", "user.update_me_avatar"},
		{"user-list-my-agents", "GET", "/c/auth/me/agents", "user.list_my_agents"},
		{"user-rename-my-agent", "PATCH", "/c/auth/me/agents/:agent_id", "user.rename_my_agent"},
		{"user-update-my-agent-card", "PUT", "/c/auth/me/agents/:agent_id/card", "user.update_my_agent_card"},
		{"user-create-user", "POST", "/c/auth/users", "user.create_user"},
		{"user-create-account", "POST", "/c/auth/accounts", "user.create_account"},
		{"user-exists", "GET", "/c/auth/users/exists", "user.exists_user"},
		{"account-exists", "GET", "/c/auth/accounts/exists", "user.exists_account"},
		{"user-get-by-email", "GET", "/c/auth/users/:email", "user.get_user_by_email"},
		{"account-get-by-email", "GET", "/c/auth/accounts/:email", "user.get_account_by_email"},
	}
	if len(cfg.Routes) != len(want) {
		t.Fatalf("routes = %d, want %d", len(cfg.Routes), len(want))
	}
	byKey := make(map[string]expectedRoute, len(want))
	for _, w := range want {
		byKey[w.method+" "+w.path] = w
	}
	for _, route := range cfg.Routes {
		key := route.Method + " " + route.Path
		w, ok := byKey[key]
		if !ok {
			t.Errorf("unexpected route %q", key)
			continue
		}
		if route.ID != w.id {
			t.Errorf("route %s id = %q, want %q", key, route.ID, w.id)
		}
		if route.Handler != w.handler {
			t.Errorf("route %s handler = %q, want %q", key, route.Handler, w.handler)
		}
		if route.Kind != httproute.KindHandler {
			t.Errorf("route %s kind = %q, want handler", key, route.Kind)
		}
		if route.Auth.Required != nil || route.Auth.Roles != nil {
			t.Errorf("route %s must inherit public auth without roles, got %+v", key, route.Auth)
		}
		if route.RateLimit != nil {
			t.Errorf("route %s must not configure rate_limit", key)
		}
		if route.Timeout != nil && route.Timeout.Value() != 5*time.Second {
			t.Errorf("route %s timeout = %s, want inherited 5s", key, route.Timeout.Value())
		}
		delete(byKey, key)
	}
	if len(byKey) != 0 {
		t.Fatalf("missing routes: %v", byKey)
	}
}

func newTestBFFHandler(t *testing.T) http.Handler {
	t.Helper()
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	handler, err := NewHandler(&Contexts{
		Auth: &authsvc.ServiceContext{},
		User: &usersvc.ServiceContext{},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	return handler
}

// New prefixes are reachable: a request without gateway-injected identity
// reaches the moved handler and gets ctxuser's 401 in the old BFF envelope.
func TestAuthBFFHandlerRequiresIdentityOnProtectedRoutes(t *testing.T) {
	handler := newTestBFFHandler(t)
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/c/auth/me"},
		{http.MethodPatch, "/c/auth/me"},
		{http.MethodGet, "/c/auth/me/agents"},
		{http.MethodGet, "/c/auth/passkey/credentials"},
		{http.MethodPost, "/agent/credentials/rotate"},
		{http.MethodPost, "/agent/credentials/revoke"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s = %d body=%s, want 401", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		var envelope response.Envelope
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("%s %s decode envelope: %v body=%s", tc.method, tc.path, err, rec.Body.String())
		}
		if envelope.Code != "UNAUTHENTICATED" {
			t.Fatalf("%s %s code = %q, want UNAUTHENTICATED", tc.method, tc.path, envelope.Code)
		}
	}
}

// The old api-gateway paths are not served by the auth BFF handler; only the
// /c/auth, /agent/auth and /agent/credentials prefixes are registered.
func TestAuthBFFHandlerOldPathsNotServed(t *testing.T) {
	handler := newTestBFFHandler(t)
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/auth/register"},
		{http.MethodPost, "/auth/login/email-code"},
		{http.MethodGet, "/auth/session"},
		{http.MethodPost, "/auth/logout"},
		{http.MethodGet, "/me"},
		{http.MethodGet, "/users"},
		{http.MethodGet, "/users/exists"},
		{http.MethodGet, "/accounts"},
		{http.MethodGet, "/accounts/exists"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
}
