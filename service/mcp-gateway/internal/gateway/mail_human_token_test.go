package gateway_test

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
)

const testHumanID = "hum_BBBBBBBBBBBBBBBBBBBBBB"

func humanAccessToken(t *testing.T, env *testEnv, scopes string) string {
	t.Helper()
	raw, _, err := env.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:     testHumanID,
		ClientID:    "mcp_mail_client",
		Audience:    testPublic,
		Issuer:      testIssuer,
		Scope:       scopes,
		AccountType: "human",
		TTL:         time.Hour,
	})
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	return raw
}

func newSurfacesBillingTestEnv(t *testing.T) (*testEnv, *fakeBillingMailBackend) {
	t.Helper()
	cfg := config.Config{
		Name:          "mcp-gateway",
		PublicURL:     testPublic,
		IssuerURL:     testIssuer,
		DataSource:    "postgres://test",
		TokenAuth:     appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:     config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
		MailOnlyHosts: []string{"mail.agtim.io"},
	}
	fake := &fakeBillingMailBackend{
		fakeMailBackend: &fakeMailBackend{},
		order:           &backend.MailOrder{ID: "ord_1", AgentID: testHumanID, Quantity: 20, Status: "granted"},
	}
	orgs := &fakeOrgBackend{}
	feedback := &fakeFeedbackBackend{}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	validator := auth.New(tokens, cfg.PublicURL, cfg.IssuerURL, cfg.PublicURL+"/.well-known/oauth-protected-resource", revocationFake{active: true})
	srv := gateway.NewSurfaces(gateway.Options{
		Config:    cfg,
		Backend:   &fakeBackend{},
		Mail:      fake,
		MailOrgs:  orgs,
		Feedback:  feedback,
		Audit:     audit,
		Validator: validator,
		Logger:    log.New(io.Discard, "", 0),
	})
	return &testEnv{handler: srv.Handler(), tokens: tokens, mail: fake.fakeMailBackend, orgs: orgs, feedback: feedback, audit: audit}, fake
}

func TestHumanMailTokenAcceptedOnlyOnMailOnlySurface(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	humanToken := humanAccessToken(t, env, "mcp:mail.read mcp:mail.write")

	// Full agtim.io surface keeps rejecting human tokens.
	rec, _ := mcpCallWithHost(t, env.handler, humanToken, "agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("full surface human status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(env.audit.records) != 0 {
		t.Fatal("rejected full-surface human request must not audit")
	}

	// Mail-only surface accepts a mail-scoped human token and routes the human
	// public id to the mail backend, audit and org tools.
	rec, response := mcpCallWithHost(t, env.handler, humanToken, "mail.agtim.io", "tools/call", map[string]any{
		"name":      "list_mailboxes",
		"arguments": map[string]any{},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("mail-only human list_mailboxes = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastAgentID != testHumanID {
		t.Fatalf("mail backend subject = %q, want human %q", env.mail.lastAgentID, testHumanID)
	}
	record := env.audit.last(t)
	if record.Tool != "list_mailboxes" || record.AccountID != testHumanID || record.Status != "ok" {
		t.Fatalf("human audit record = %+v", record)
	}

	rec, response = mcpCallWithHost(t, env.handler, humanToken, "mail.agtim.io", "tools/call", map[string]any{
		"name":      "create_organization",
		"arguments": map[string]any{"name": "Human Org"},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("mail-only human create_organization = %d %s", rec.Code, rec.Body.String())
	}
	if env.orgs.lastAccountID != testHumanID {
		t.Fatalf("org backend subject = %q, want human %q", env.orgs.lastAccountID, testHumanID)
	}

	rec, response = mcpCallWithHost(t, env.handler, humanToken, "mail.agtim.io", "tools/call", map[string]any{
		"name": "submit_feedback",
		"arguments": map[string]any{
			"category": "bug", "title": "Human feedback", "content": "details", "client_request_id": "human-fb-1",
		},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("mail-only human submit_feedback = %d %s", rec.Code, rec.Body.String())
	}
	if call := env.feedback.lastCall(); call.UserID != testHumanID {
		t.Fatalf("feedback identity = %q, want human %q", call.UserID, testHumanID)
	}

	// Human tokens with non-mail scopes are rejected even on the mail surface.
	badToken := humanAccessToken(t, env, "mcp:mail.read mcp:message.read")
	rec, _ = mcpCallWithHost(t, env.handler, badToken, "mail.agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("human token with IM scope status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHumanMailTokenGetMailOrderUsesHumanSubject(t *testing.T) {
	env, billing := newSurfacesBillingTestEnv(t)
	humanToken := humanAccessToken(t, env, "mcp:mail.read")
	rec, response := mcpCallWithHost(t, env.handler, humanToken, "mail.agtim.io", "tools/call", map[string]any{
		"name":      "get_mail_order",
		"arguments": map[string]any{"order_id": "ord_1"},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("human get_mail_order = %d %s", rec.Code, rec.Body.String())
	}
	if billing.lastOrder != [3]string{"ord_1", testHumanID, ""} {
		t.Fatalf("get_mail_order forwarded = %+v, want subject %q", billing.lastOrder, testHumanID)
	}
}

func TestHumanMailTokenRejectedByAgentREST(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	humanToken := humanAccessToken(t, env, "mcp:mail.read")
	for _, host := range []string{"agtim.io", "mail.agtim.io"} {
		req := httptest.NewRequest(http.MethodGet, "/agent/mailbox/v1/mailboxes", nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+humanToken)
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Agent REST host %s human status = %d body=%s", host, rec.Code, rec.Body.String())
		}
	}
	if env.mail.lastAgentID != "" {
		t.Fatalf("rejected human REST request reached mail backend: %q", env.mail.lastAgentID)
	}
}

func TestMailOnlyProtectedResourceMetadataAdvertisesOnlyMailScopes(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	for _, tc := range []struct {
		host        string
		resource    string
		name        string
		wantMessage bool
	}{
		{host: "mail.agtim.io", resource: "https://mail.agtim.io", name: "Agent Mail MCP gateway", wantMessage: false},
		{host: "agtim.io", resource: testPublic, name: "agents_im MCP gateway", wantMessage: true},
	} {
		req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s metadata status = %d", tc.host, rec.Code)
		}
		var meta map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
			t.Fatalf("decode metadata: %v", err)
		}
		if meta["resource"] != tc.resource || meta["resource_name"] != tc.name {
			t.Fatalf("%s metadata resource/name = %v/%v", tc.host, meta["resource"], meta["resource_name"])
		}
		scopes, _ := meta["scopes_supported"].([]any)
		seenMessage := false
		for _, value := range scopes {
			if value == "mcp:message.read" {
				seenMessage = true
			}
			if !tc.wantMessage && value != scope.MailRead && value != scope.MailWrite {
				t.Fatalf("%s mail-only metadata advertises non-mail scope %v", tc.host, value)
			}
		}
		if seenMessage != tc.wantMessage {
			t.Fatalf("%s metadata message scope seen=%v want=%v scopes=%v", tc.host, seenMessage, tc.wantMessage, scopes)
		}
	}
}

func TestAgentTokenMailToolsStillUseAgentSubject(t *testing.T) {
	env := newSurfacesTestEnv(t, "mail.agtim.io")
	agentToken := env.accessToken(t, "mcp:mail.read")
	rec, response := mcpCallWithHost(t, env.handler, agentToken, "mail.agtim.io", "tools/call", map[string]any{
		"name":      "list_mailboxes",
		"arguments": map[string]any{},
	}, nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("agent list_mailboxes = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatalf("agent mail subject = %q, want %q", env.mail.lastAgentID, testAgentID)
	}
	if record := env.audit.last(t); record.AccountID != testAgentID {
		t.Fatalf("agent audit record = %+v", record)
	}

	// A human token is still rejected for a mail tool if the scope includes IM.
	human := humanAccessToken(t, env, "mcp:message.read")
	rec, _ = mcpCallWithHost(t, env.handler, human, "mail.agtim.io", "tools/list", nil, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid_token") {
		t.Fatalf("human IM-scope token status = %d body=%s", rec.Code, rec.Body.String())
	}
}
