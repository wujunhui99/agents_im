package gateway_test

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

// mailOnlyToolNames is the exact Agent Mail surface (registerMailTools plus
// registerMailBillingTools) exposed on https://mail.agtim.io/mcp.
var mailOnlyToolNames = []string{
	"assign_mailbox_organization",
	"claim_mailbox",
	"create_organization",
	"get_mail_order",
	"get_mail_plans",
	"get_mailbox",
	"get_mailbox_quota",
	"join_organization",
	"list_inbox",
	"list_mailbox_domains",
	"list_mailboxes",
	"list_organization_inbox",
	"list_organization_mailboxes",
	"list_organizations",
	"read_email",
	"read_organization_email",
	"remove_mailbox_organization",
	"submit_feedback",
}

func newSurfacesTestEnv(t *testing.T, mailOnlyHosts ...string) *testEnv {
	t.Helper()
	cfg := config.Config{
		Name:          "mcp-gateway",
		PublicURL:     testPublic,
		IssuerURL:     testIssuer,
		DataSource:    "postgres://test",
		TokenAuth:     appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:     config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
		MailOnlyHosts: mailOnlyHosts,
	}
	be := &fakeBackend{states: []backend.ConversationState{{
		ConversationID: "group:grp_AAAAAAAAAAAAAAAAAAAAAA",
		MaxSeq:         3,
		HasReadSeq:     1,
		UnreadCount:    2,
	}}}
	mail := &fakeMailBackend{}
	orgs := &fakeOrgBackend{}
	feedback := &fakeFeedbackBackend{}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	validator := auth.New(tokens, cfg.PublicURL, cfg.IssuerURL, cfg.PublicURL+"/.well-known/oauth-protected-resource", revocationFake{active: true})
	srv := gateway.NewSurfaces(gateway.Options{
		Config:    cfg,
		Backend:   be,
		Mail:      mail,
		MailOrgs:  orgs,
		Feedback:  feedback,
		Audit:     audit,
		Validator: validator,
		Logger:    log.New(io.Discard, "", 0),
	})
	return &testEnv{handler: srv.Handler(), tokens: tokens, backend: be, mail: mail, orgs: orgs, feedback: feedback, audit: audit}
}

// mcpCallWithHost posts one JSON-RPC request to /mcp with an explicit Host and
// optional extra headers.
func mcpCallWithHost(t *testing.T, handler http.Handler, accessToken, host, method string, params map[string]any, headers map[string]string) (*httptest.ResponseRecorder, rpcResponse) {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "gateway-test", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if name, ok := params["name"].(string); ok {
		req.Header.Set("Mcp-Name", name)
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var response rpcResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	return rec, response
}

func listedToolNames(t *testing.T, handler http.Handler, accessToken, host string) []string {
	t.Helper()
	rec, response := mcpCallWithHost(t, handler, accessToken, host, "tools/list", nil, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list on %s = %d %s", host, rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func assertToolNames(t *testing.T, label string, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s tools/list mismatch: got=%v want=%v", label, got, want)
	}
}

func TestMailOnlySurfaceExposesExactlyMailTools(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	tokenValue := env.accessToken(t, "mcp:mail.read mcp:message.read")
	got := listedToolNames(t, env.handler, tokenValue, "mail.agtim.io")
	assertToolNames(t, "mail-only", got, mailOnlyToolNames)

	// No IM/social/media/listener tool may be exposed on the mail-only surface.
	forbidden := []string{
		"send_message", "pull_messages", "list_conversations", "list_groups", "list_contacts",
		"list_my_agents", "get_agent_card", "register_listener", "set_private_listen",
		"create_upload_intent", "get_my_profile", "get_user_profile",
	}
	for _, name := range got {
		for _, banned := range forbidden {
			if name == banned {
				t.Fatalf("mail-only surface lists forbidden tool %q", name)
			}
		}
	}

	// The mail-only surface advertises no resources and no listener-inbox template.
	rec, response := mcpCallWithHost(t, env.handler, tokenValue, "mail.agtim.io", "server/discover", nil, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("server/discover = %d %s", rec.Code, rec.Body.String())
	}
	var discover struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(response.Result, &discover); err != nil {
		t.Fatalf("decode discover: %v", err)
	}
	if _, ok := discover.Capabilities["resources"]; ok {
		t.Fatalf("mail-only capabilities must not advertise resources: %v", discover.Capabilities)
	}
	for _, method := range []string{"resources/list", "resources/templates/list"} {
		rec, response := mcpCallWithHost(t, env.handler, tokenValue, "mail.agtim.io", method, nil, nil)
		if response.Error != nil {
			continue
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", method, rec.Code, rec.Body.String())
		}
		if strings.Contains(string(response.Result), "agents-im://listeners") || strings.Contains(string(response.Result), "listener_inbox") {
			t.Fatalf("mail-only %s must not expose the listener resource: %s", method, response.Result)
		}
	}
}

func TestFullSurfaceToolListUnchanged(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	tokenValue := env.accessToken(t, "mcp:mail.read mcp:message.read")
	got := listedToolNames(t, env.handler, tokenValue, "agtim.io")

	goldenPath := filepath.Join("..", "..", "..", "..", "scripts", "test", "contract", "fixtures", "mcp-tools-list.golden.json")
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s: %v", goldenPath, err)
	}
	var golden struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	want := make([]string, 0, len(golden.Tools))
	for _, tool := range golden.Tools {
		want = append(want, tool.Name)
	}
	sort.Strings(want)
	assertToolNames(t, "full", got, want)

	// The full surface keeps every mail tool and the listener-inbox resource.
	for _, name := range mailOnlyToolNames {
		if !contains(got, name) {
			t.Fatalf("full surface missing mail tool %q", name)
		}
	}
	rec, response := mcpCallWithHost(t, env.handler, tokenValue, "agtim.io", "resources/templates/list", nil, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("full resources/templates/list = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(response.Result), "agents-im://listeners/{listener_id}/inbox") {
		t.Fatalf("full surface missing listener-inbox resource template: %s", response.Result)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestSurfacesRouteProfileByHostAllowlist(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	tokenValue := env.accessToken(t, "mcp:mail.read mcp:message.read")

	mailHosts := []string{"mail.agtim.io", "MAIL.AGTIM.IO:443", "mail.agtim.io."}
	for _, host := range mailHosts {
		assertToolNames(t, "host "+host, listedToolNames(t, env.handler, tokenValue, host), mailOnlyToolNames)
	}
	fullHosts := []string{"agtim.io", "localhost:8090", "uat.agtim.io", "mail.agtim.io.evil.example", "other.example"}
	for _, host := range fullHosts {
		got := listedToolNames(t, env.handler, tokenValue, host)
		if len(got) == len(mailOnlyToolNames) {
			t.Fatalf("host %q must use the full surface, got %d tools", host, len(got))
		}
		if !contains(got, "send_message") || !contains(got, "list_mailboxes") {
			t.Fatalf("host %q full surface missing expected tools (got %d)", host, len(got))
		}
	}

	// Arbitrary headers must never select a profile; only the Host allowlist does.
	spoofHeaders := map[string]string{"X-MCP-Profile": "mail", "X-Forwarded-Host": "mail.agtim.io", "X-Original-Host": "mail.agtim.io"}
	got := listedToolNamesWithHeaders(t, env.handler, tokenValue, "agtim.io", spoofHeaders)
	if !contains(got, "send_message") || len(got) == len(mailOnlyToolNames) {
		t.Fatalf("header spoofing must not select the mail-only surface: %d tools", len(got))
	}
	got = listedToolNamesWithHeaders(t, env.handler, tokenValue, "mail.agtim.io", map[string]string{"X-MCP-Profile": "full"})
	assertToolNames(t, "mail host with full header", got, mailOnlyToolNames)

	// GET /mcp returns 405 on both hosts, same as the existing gateway.
	for _, host := range []string{"mail.agtim.io", "agtim.io"} {
		req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET /mcp Host %s status = %d, want 405", host, rec.Code)
		}
	}
}

func listedToolNamesWithHeaders(t *testing.T, handler http.Handler, accessToken, host string, headers map[string]string) []string {
	t.Helper()
	rec, response := mcpCallWithHost(t, handler, accessToken, host, "tools/list", nil, headers)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list on %s = %d %s", host, rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func rawToolsByName(t *testing.T, handler http.Handler, accessToken, host string) map[string]string {
	t.Helper()
	rec, response := mcpCallWithHost(t, handler, accessToken, host, "tools/list", nil, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list on %s = %d %s", host, rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	out := make(map[string]string, len(result.Tools))
	for _, raw := range result.Tools {
		var head struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			t.Fatalf("decode tool entry: %v", err)
		}
		var normalized map[string]any
		if err := json.Unmarshal(raw, &normalized); err != nil {
			t.Fatalf("decode tool entry %s: %v", head.Name, err)
		}
		canonical, err := json.Marshal(normalized)
		if err != nil {
			t.Fatalf("marshal tool entry %s: %v", head.Name, err)
		}
		out[head.Name] = string(canonical)
	}
	return out
}

func TestMailOnlyToolDefinitionsMatchFullSurface(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	tokenValue := env.accessToken(t, "mcp:mail.read mcp:message.read")
	mailOnly := rawToolsByName(t, env.handler, tokenValue, "mail.agtim.io")
	full := rawToolsByName(t, env.handler, tokenValue, "agtim.io")
	for _, name := range mailOnlyToolNames {
		mailDef, ok := mailOnly[name]
		if !ok {
			t.Fatalf("mail-only surface missing %q", name)
		}
		fullDef, ok := full[name]
		if !ok {
			t.Fatalf("full surface missing %q", name)
		}
		if mailDef != fullDef {
			t.Fatalf("tool %q definition differs between surfaces:\n mail-only: %s\n full: %s", name, mailDef, fullDef)
		}
	}
}

func TestMailOnlySurfaceUnauthenticatedIs401(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	rec, _ := mcpCallWithHost(t, env.handler, "", "mail.agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, "resource_metadata=") || !strings.Contains(challenge, "resource_metadata=\"https://mail.agtim.io/.well-known/oauth-protected-resource\"") {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if len(env.audit.records) != 0 {
		t.Fatal("unauthenticated mail-only requests must not write audit rows")
	}

	// The OAuth audience remains https://agtim.io; a token minted for a
	// mail.agtim.io audience is rejected rather than accepted by a new audience.
	wrongAudience, _, err := env.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: testAgentID, ClientID: testClient, Audience: "https://mail.agtim.io",
		Issuer: testIssuer, Scope: "mcp:mail.read", TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	rec, _ = mcpCallWithHost(t, env.handler, wrongAudience, "mail.agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("mail-audience token status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMailOnlyProtectedResourceMetadataPerHost(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	for _, path := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
	} {
		for _, tc := range []struct {
			host     string
			resource string
		}{
			{host: "mail.agtim.io", resource: "https://mail.agtim.io"},
			{host: "agtim.io", resource: testPublic},
			{host: "unlisted.example", resource: testPublic},
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = tc.host
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s status = %d body=%s", tc.host, path, rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("%s %s Content-Type = %q", tc.host, path, ct)
			}
			var meta map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
				t.Fatalf("%s %s decode: %v", tc.host, path, err)
			}
			if meta["resource"] != tc.resource {
				t.Fatalf("%s %s resource = %v, want %q", tc.host, path, meta["resource"], tc.resource)
			}
			servers, _ := meta["authorization_servers"].([]any)
			if len(servers) != 1 || servers[0] != testIssuer {
				t.Fatalf("%s %s authorization_servers = %v, want [%s]", tc.host, path, meta["authorization_servers"], testIssuer)
			}
		}
	}
}

func TestFullSurface401KeepsMainResourceMetadata(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	rec, _ := mcpCallWithHost(t, env.handler, "", "agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, "resource_metadata=\""+testPublic+"/.well-known/oauth-protected-resource\"") {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
}

func TestMailOnlySurfaceCannotCallIMTools(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	tokenValue := env.accessToken(t, "mcp:mail.read mcp:message.write mcp:message.read")
	rec, response := mcpCallWithHost(t, env.handler, tokenValue, "mail.agtim.io", "tools/call", map[string]any{
		"name": "send_message",
		"arguments": map[string]any{
			"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
			"content":       "should not send",
			"client_msg_id": "mail-only-im",
		},
	}, nil)
	if rec.Code == http.StatusOK || response.Error == nil || !strings.Contains(response.Error.Message, "unknown tool") {
		t.Fatalf("mail-only IM tool call must fail as unregistered: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if env.backend.lastSend.Content != "" || env.backend.lastSend.ClientMessageID != "" {
		t.Fatalf("mail-only endpoint must not reach the IM backend: %+v", env.backend.lastSend)
	}
	if len(env.audit.records) != 0 {
		t.Fatalf("unregistered tool call must not write an audit row: %+v", env.audit.records)
	}

	// A mail tool works on the mail-only surface with the same identity,
	// mailbox backend and audit authority.
	rec, response = mcpCallWithHost(t, env.handler, env.accessToken(t, "mcp:mail.read"), "mail.agtim.io", "tools/call", map[string]any{
		"name":      "list_mailboxes",
		"arguments": map[string]any{},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("mail-only list_mailboxes = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatalf("mail backend agent = %q, want %q", env.mail.lastAgentID, testAgentID)
	}
	record := env.audit.last(t)
	if record.Tool != "list_mailboxes" || record.AccountID != testAgentID || record.Status != store.StatusOK {
		t.Fatalf("audit record = %+v", record)
	}

	// Existing per-tool scope enforcement is unchanged on the mail-only surface.
	rec, _ = mcpCallWithHost(t, env.handler, env.accessToken(t, "mcp:message.read"), "mail.agtim.io", "tools/call", map[string]any{
		"name":      "list_mailboxes",
		"arguments": map[string]any{},
	}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing mail scope status = %d body=%s", rec.Code, rec.Body.String())
	}
}
