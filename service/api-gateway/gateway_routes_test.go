package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
	"google.golang.org/grpc"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
	adminsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	authsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	friendssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/svc"
	groupssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	mailbff "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/mail"
	mediasvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/svc"
	msgsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	organizationssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	subscriptionbff "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/subscription"
	usersvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/routes"
)

// routeTableFile is the canonical K8s ConfigMap content checked into deploy/.
const routeTableFile = "../../deploy/k8s/routes.yaml"

// deploymentRouteTableFile is the local copy used by scripts/dev and local runs.
const deploymentRouteTableFile = "../../deploy/k8s/etc/routes.yaml"

type stubConn struct{}

type stubRoleResolver struct{}

func (stubRoleResolver) HasRole(context.Context, string, string) (bool, error) { return true, nil }

func (stubConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error { return nil }

func (stubConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("streaming is not used in this test")
}

func testContexts() httpDomainContexts {
	return httpDomainContexts{
		User:          &usersvc.ServiceContext{},
		Auth:          &authsvc.ServiceContext{},
		Friends:       &friendssvc.ServiceContext{},
		Groups:        &groupssvc.ServiceContext{},
		Organizations: &organizationssvc.ServiceContext{},
		Msg:           &msgsvc.ServiceContext{},
		Admin:         &adminsvc.ServiceContext{},
		Media:         &mediasvc.ServiceContext{},
		Mail:          &mailbff.ServiceContext{},
		Subscription:  &subscriptionbff.ServiceContext{},
	}
}

func testCatalog() *routes.Catalog {
	catalog := routes.NewCatalog()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(catalog.Add("identity", stubConn{}, "user.v1.User"))
	must(catalog.Add("identity", stubConn{}, "auth.v1.Auth"))
	must(catalog.Add("social", stubConn{}, "friends.v1.Friends"))
	must(catalog.Add("social", stubConn{}, "groups.v1.Groups"))
	must(catalog.Add("social", stubConn{}, "org.v1.Organizations"))
	must(catalog.Add("messages", stubConn{}, "msg.v1.Msg"))
	must(catalog.Add("resource", stubConn{}, "media.v1.Media"))
	must(catalog.Add("admin", stubConn{}, "admin.v1.Admin"))
	return catalog
}

func loadDefaultTable(t *testing.T) *routes.Table {
	t.Helper()
	probes := map[string]http.HandlerFunc{
		"healthz":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("healthz")) },
		"readyz":   func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("readyz")) },
		"metrics":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("metrics")) },
		"features": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("features")) },
	}
	handlers, err := buildHandlerRegistry(testContexts(), probes)
	if err != nil {
		t.Fatalf("build handler registry: %v", err)
	}
	table, err := routes.LoadTable(routeTableFile, routes.Options{
		Handlers: handlers,
		Catalog:  testCatalog(),
		Roles:    stubRoleResolver{},
		Auth:     func(next http.HandlerFunc) http.HandlerFunc { return next },
	})
	if err != nil {
		t.Fatalf("load %s: %v", routeTableFile, err)
	}
	return table
}

// expectedEndpoints is the complete pre-refactor HTTP surface, transcribed from
// the deleted go-zero route registrations. The ConfigMap-driven table must cover
// every one of these method+path pairs.
var expectedEndpoints = []string{
	"GET /healthz",
	"GET /readyz",
	"GET /metrics",
	"GET /features",
	"POST /auth/register/email-code",
	"POST /auth/register",
	"POST /auth/login/email-code",
	"POST /auth/login/with-email-code",
	"POST /auth/login/admin-password",
	"POST /auth/login/reviewer",
	"POST /auth/validate",
	"GET /auth/session",
	"POST /auth/logout",
	"POST /auth/passkey/login/begin",
	"POST /auth/passkey/login/finish",
	"POST /auth/passkey/register/begin",
	"POST /auth/passkey/register/finish",
	"GET /auth/passkey/credentials",
	"PATCH /auth/passkey/credentials/:id",
	"DELETE /auth/passkey/credentials/:id",
	"POST /agent/auth/register",
	"POST /agent/auth/login",
	"POST /agent/auth/verify-email",
	"POST /agent/auth/resend-verification",
	"POST /agent/auth/forgot-password",
	"POST /agent/auth/reset-password",
	"POST /agent/credentials/rotate",
	"POST /agent/credentials/revoke",
	"GET /me",
	"PATCH /me",
	"PATCH /me/avatar",
	"GET /me/agents",
	"PATCH /me/agents/:agent_id",
	"PUT /me/agents/:agent_id/card",
	"POST /users",
	"POST /accounts",
	"GET /users/exists",
	"GET /accounts/exists",
	"GET /users/:email",
	"GET /accounts/:email",
	"POST /friends",
	"GET /friends",
	"GET /friends/requests",
	"POST /friends/requests/:user_id/accept",
	"POST /friends/requests/:user_id/reject",
	"DELETE /friends/:user_id",
	"GET /friends/:user_id",
	"POST /groups",
	"GET /groups",
	"GET /groups/:group_id",
	"PATCH /groups/:group_id",
	"POST /groups/:group_id/members",
	"GET /groups/:group_id/members",
	"DELETE /groups/:group_id/members/:user_id",
	"DELETE /groups/:group_id/members/me",
	"POST /organizations",
	"GET /organizations",
	"POST /organizations/join",
	"GET /organizations/:org_id",
	"PATCH /organizations/:org_id",
	"POST /organizations/:org_id/members",
	"GET /organizations/:org_id/members",
	"DELETE /organizations/:org_id/members/:account_id",
	"POST /organizations/:org_id/leave",
	"GET /organizations/:org_id/agents",
	"GET /organizations/:org_id/agent-policy",
	"PUT /organizations/:org_id/agent-policy",
	"GET /me/agent-friend-requests",
	"POST /me/agent-friend-requests/approve",
	"POST /me/agent-friend-requests/reject",
	"POST /messages",
	"GET /conversations/:conversation_id/messages",
	"GET /conversations/seqs",
	"POST /conversations/:conversation_id/read",
	"POST /feedback",
	"GET /agent/conversations/seqs",
	"GET /agent/conversations/:conversation_id/messages",
	"POST /agent/messages",
	"POST /agent/conversations/:conversation_id/read",
	"GET /me/paired-agent",
	"POST /media/uploads",
	"POST /media/uploads/:media_id/complete",
	"GET /media/:media_id/download-url",
	"GET /media/avatars/:media_id",
	"GET /mail/agents",
	"GET /mail/agents/:agent_id/summary",
	"POST /mail/agents/:agent_id/mailboxes",
	"GET /mail/agents/:agent_id/domains",
	"GET /mail/agents/:agent_id/mailboxes/:mailbox_id/messages",
	"GET /mail/agents/:agent_id/mailboxes/:mailbox_id/messages/:message_id",
	"GET /mail/organizations/:org_id/mailboxes",
	"GET /mail/organizations/:org_id/mailboxes/:mailbox_id/messages",
	"GET /mail/organizations/:org_id/mailboxes/:mailbox_id/messages/:message_id",
	"PUT /mail/agents/:agent_id/mailboxes/:mailbox_id/organization",
	"DELETE /mail/agents/:agent_id/mailboxes/:mailbox_id/organization",
	"GET /mail/plans",
	"POST /mail/agents/:agent_id/orders",
	"GET /mail/orders/:order_id",
	"GET /subscription/plans",
	"GET /subscription",
	"POST /subscription/checkout",
	"POST /subscription/upgrade",
	"POST /subscription/cancel",
	"POST /subscription/resume",
	"POST /subscription/portal",
	"POST /subscription/webhook/creem",
	"GET /admin/dashboard",
	"GET /admin/conversations/:conversation_id/messages",
	"GET /admin/users",
	"GET /admin/users/:account_id",
	"GET /admin/users/:account_id/friends",
	"POST /admin/test-accounts",
	"GET /admin/users/:account_id/conversations",
	"GET /admin/feedback",
	"GET /admin/feedback/:feedback_id",
	"PATCH /admin/feedback/:feedback_id",
	"GET /admin/config/configmaps",
	"GET /admin/config/configmaps/:name",
	"GET /admin/config/secrets",
	"GET /admin/config/secrets/:name",
}

func TestDefaultRouteTableCoversEveryExistingEndpoint(t *testing.T) {
	table := loadDefaultTable(t)
	stats := table.Stats()
	if stats.Total != len(expectedEndpoints) {
		t.Fatalf("route table has %d routes, want %d", stats.Total, len(expectedEndpoints))
	}
	if stats.RPC+stats.Handler != stats.Total {
		t.Fatalf("kind mismatch: %+v", stats)
	}
	if stats.RPC != 2 {
		t.Fatalf("rpc routes=%d, want 2 (user/account exists)", stats.RPC)
	}

	actual := make([]string, 0, len(expectedEndpoints))
	for _, info := range table.Routes() {
		actual = append(actual, info.Method+" "+info.Path)
	}
	sort.Strings(actual)
	want := append([]string(nil), expectedEndpoints...)
	sort.Strings(want)
	if strings.Join(actual, "\n") != strings.Join(want, "\n") {
		t.Fatalf("route coverage mismatch:\n--- actual (%d)\n%s\n--- want (%d)\n%s",
			len(actual), strings.Join(actual, "\n"), len(want), strings.Join(want, "\n"))
	}
}

func TestDefaultRouteTableServesProbesWithoutAuth(t *testing.T) {
	table := loadDefaultTable(t)
	for _, target := range []string{"/healthz", "/readyz", "/metrics"} {
		recorder := httptest.NewRecorder()
		table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}

	// A known path with the wrong method is a 405, not a 404.
	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz status=%d", recorder.Code)
	}
}

func TestDeploymentRouteTableCopyMatchesK8sConfigMap(t *testing.T) {
	canonical, err := os.ReadFile(routeTableFile)
	if err != nil {
		t.Fatalf("read %s: %v", routeTableFile, err)
	}
	deploymentCopy, err := os.ReadFile(deploymentRouteTableFile)
	if err != nil {
		t.Fatalf("read %s: %v", deploymentRouteTableFile, err)
	}
	if string(canonical) != string(deploymentCopy) {
		t.Fatalf("%s drifted from %s; keep the two copies identical", deploymentRouteTableFile, routeTableFile)
	}
}

func TestLocalAPIGatewayConfigPointsAtExistingRouteTable(t *testing.T) {
	var cfg config.Config
	if err := conf.Load("etc/api-gateway.yaml", &cfg, conf.UseEnv()); err != nil {
		t.Fatalf("load service/api-gateway/etc/api-gateway.yaml: %v", err)
	}
	// Resolve exactly as the binary would from the repo root (the go-run and
	// scripts/dev invocation), while this test's CWD is service/api-gateway.
	resolved := resolveRoutesFile("../../service/api-gateway/etc/api-gateway.yaml", cfg.RoutesFile)
	if _, err := os.Stat(resolved); err != nil {
		t.Fatalf("resolved routes file %q (from %q): %v", resolved, cfg.RoutesFile, err)
	}
}

func TestResolveRoutesFilePrecedence(t *testing.T) {
	t.Setenv("GATEWAY_ROUTES_FILE", "")
	if got := resolveRoutesFile("etc/api-gateway.yaml", ""); got != "/config/routes.yaml" {
		t.Fatalf("default routes file=%q", got)
	}

	t.Setenv("GATEWAY_ROUTES_FILE", "/tmp/from-env.yaml")
	if got := resolveRoutesFile("etc/api-gateway.yaml", "/tmp/from-config.yaml"); got != "/tmp/from-env.yaml" {
		t.Fatalf("env should win, got %q", got)
	}
}

func TestDefaultRouteTableKeepsPublicAllowlist(t *testing.T) {
	table := loadDefaultTable(t)
	public := make([]string, 0)
	for _, info := range table.Routes() {
		route, ok := table.Route(info.ID)
		if !ok {
			t.Fatalf("route %s missing from byID index", info.ID)
		}
		if !route.Auth.Required {
			public = append(public, info.ID)
		}
	}
	sort.Strings(public)
	want := []string{
		"account-exists",
		"account-get-by-email",
		"auth-login-admin-password",
		"auth-login-reviewer",
		"auth-login-with-email-code",
		"auth-logout",
		"auth-session",
		"auth-register",
		"auth-register-email-code",
		"auth-send-login-email-code",
		"auth-validate",
		"auth-passkey-login-begin",
		"auth-passkey-login-finish",
		"agent-forgot-password",
		"agent-login",
		"agent-register",
		"agent-resend-verification",
		"agent-reset-password",
		"agent-verify-email",
		"features",
		"healthz",
		"mail-plans",
		"media-avatar",
		"metrics",
		"readyz",
		"subscription-plans",
		"subscription-webhook-creem",
		"user-create-account",
		"user-create-user",
		"user-exists",
		"user-get-by-email",
	}
	sort.Strings(want)
	if strings.Join(public, ",") != strings.Join(want, ",") {
		t.Fatalf("public routes drifted:\n got: %v\nwant: %v", public, want)
	}

	for _, id := range []string{"user-exists", "account-exists"} {
		route, _ := table.Route(id)
		if route.Kind != "rpc" {
			t.Fatalf("%s kind=%q, want rpc", id, route.Kind)
		}
	}
}

func TestAdminConfigRoutesAreReadOnlyAndAdminOnly(t *testing.T) {
	table := loadDefaultTable(t)
	paths := []string{
		"/admin/config/configmaps",
		"/admin/config/configmaps/agents-im-config",
		"/admin/config/secrets",
		"/admin/config/secrets/agents-im-secrets",
	}
	for _, target := range paths {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			recorder := httptest.NewRecorder()
			table.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status=%d, want 405", method, target, recorder.Code)
			}
		}
	}

	for _, id := range []string{
		"admin-config-list-configmaps",
		"admin-config-get-configmap",
		"admin-config-list-secrets",
		"admin-config-get-secret",
	} {
		route, ok := table.Route(id)
		if !ok {
			t.Fatalf("route %s missing", id)
		}
		if !route.Auth.Required || len(route.Auth.Roles) != 1 || route.Auth.Roles[0] != "admin" {
			t.Fatalf("route %s auth = %+v, want required admin", id, route.Auth)
		}
	}
}

func TestAgentChatRoutesRequireAuthAndUseRegisteredHandlers(t *testing.T) {
	table := loadDefaultTable(t)
	want := map[string]struct {
		method  string
		path    string
		handler string
	}{
		"agent-conversation-seqs":     {http.MethodGet, "/agent/conversations/seqs", "msg.agent_get_conversation_seqs"},
		"agent-conversation-messages": {http.MethodGet, "/agent/conversations/:conversation_id/messages", "msg.agent_pull_messages"},
		"agent-send-message":          {http.MethodPost, "/agent/messages", "msg.agent_send_message"},
		"agent-conversation-read":     {http.MethodPost, "/agent/conversations/:conversation_id/read", "msg.agent_mark_conversation_as_read"},
	}
	for id, expected := range want {
		route, ok := table.Route(id)
		if !ok {
			t.Fatalf("route %s missing", id)
		}
		if route.Method != expected.method || route.Path != expected.path {
			t.Fatalf("route %s = %s %s, want %s %s", id, route.Method, route.Path, expected.method, expected.path)
		}
		if route.Kind != routes.KindHandler || route.Handler != expected.handler {
			t.Fatalf("route %s kind/handler = %s/%s, want handler/%s", id, route.Kind, route.Handler, expected.handler)
		}
		if !route.Auth.Required || len(route.Auth.Roles) != 0 {
			t.Fatalf("route %s auth = %+v, want authenticated without role restriction", id, route.Auth)
		}
	}
}

func TestPairedAgentRouteRequiresAuthAndUsesRegisteredHandler(t *testing.T) {
	table := loadDefaultTable(t)
	route, ok := table.Route("agent-paired-agent")
	if !ok {
		t.Fatal("route agent-paired-agent missing")
	}
	if route.Method != http.MethodGet || route.Path != "/me/paired-agent" {
		t.Fatalf("route = %s %s, want GET /me/paired-agent", route.Method, route.Path)
	}
	if route.Kind != routes.KindHandler || route.Handler != "msg.get_paired_agent" {
		t.Fatalf("route kind/handler = %s/%s, want handler/msg.get_paired_agent", route.Kind, route.Handler)
	}
	if !route.Auth.Required || len(route.Auth.Roles) != 0 {
		t.Fatalf("route auth = %+v, want authenticated without role restriction", route.Auth)
	}
}

func TestSubscriptionRoutesUseRegisteredHandlersAndAuth(t *testing.T) {
	table := loadDefaultTable(t)
	want := map[string]struct {
		method  string
		path    string
		handler string
		public  bool
	}{
		"subscription-plans":         {http.MethodGet, "/subscription/plans", "subscription.get_plans", true},
		"subscription-get":           {http.MethodGet, "/subscription", "subscription.get_subscription", false},
		"subscription-checkout":      {http.MethodPost, "/subscription/checkout", "subscription.create_checkout", false},
		"subscription-upgrade":       {http.MethodPost, "/subscription/upgrade", "subscription.upgrade", false},
		"subscription-cancel":        {http.MethodPost, "/subscription/cancel", "subscription.cancel", false},
		"subscription-resume":        {http.MethodPost, "/subscription/resume", "subscription.resume", false},
		"subscription-portal":        {http.MethodPost, "/subscription/portal", "subscription.portal", false},
		"subscription-webhook-creem": {http.MethodPost, "/subscription/webhook/creem", "subscription.webhook_creem", true},
	}
	for id, expected := range want {
		route, ok := table.Route(id)
		if !ok {
			t.Fatalf("route %s missing", id)
		}
		if route.Method != expected.method || route.Path != expected.path {
			t.Fatalf("route %s = %s %s, want %s %s", id, route.Method, route.Path, expected.method, expected.path)
		}
		if route.Kind != routes.KindHandler || route.Handler != expected.handler {
			t.Fatalf("route %s kind/handler = %s/%s, want handler/%s", id, route.Kind, route.Handler, expected.handler)
		}
		if route.Auth.Required == expected.public {
			t.Fatalf("route %s auth required=%v, want public=%v", id, route.Auth.Required, expected.public)
		}
	}
}

func TestReviewLoginRouteIsPublicDedicatedHandler(t *testing.T) {
	table := loadDefaultTable(t)
	route, ok := table.Route("auth-login-reviewer")
	if !ok {
		t.Fatal("route auth-login-reviewer missing")
	}
	if route.Method != http.MethodPost || route.Path != "/auth/login/reviewer" {
		t.Fatalf("route = %s %s, want POST /auth/login/reviewer", route.Method, route.Path)
	}
	if route.Kind != routes.KindHandler || route.Handler != "auth.login_reviewer" {
		t.Fatalf("route kind/handler = %s/%s, want handler/auth.login_reviewer", route.Kind, route.Handler)
	}
	if route.Auth.Required {
		t.Fatalf("review login route auth = %+v, want public with handler-side config gate and rate limit", route.Auth)
	}
}
