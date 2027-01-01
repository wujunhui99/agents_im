package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

func (e *testEnv) addMailClient(t *testing.T, clientID, scopes string) {
	t.Helper()
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	e.store.clients[clientID] = &store.Client{
		ClientID:                clientID,
		ClientName:              "Mail Client",
		RedirectURIs:            []string{testRedirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		Scopes:                  scopes,
		TokenEndpointAuthMethod: store.AuthMethodNone,
		Source:                  store.ClientSourceDCR,
	}
}

func mailAuthorizeValues(challenge, clientID, scopeValue, resource string) url.Values {
	q := authorizeQuery(challenge)
	q.Set("client_id", clientID)
	if scopeValue == "" {
		q.Del("scope")
	} else {
		q.Set("scope", scopeValue)
	}
	if resource != "" {
		q.Set("resource", resource)
	}
	return q
}

func authorizeCodeFromRedirect(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	code := location.Query().Get("code")
	if code == "" {
		t.Fatalf("missing code in redirect: %s", location)
	}
	return code
}

func (e *testEnv) snapshotProvisioning() map[string]int {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	bindings := 0
	for _, byClient := range e.store.bindings {
		bindings += len(byClient)
	}
	return map[string]int{
		"accounts":            len(e.store.accounts),
		"agentOwners":         len(e.store.agentOwners),
		"bindings":            bindings,
		"consents":            len(e.store.consents),
		"findAgentForClient":  e.store.findAgentForClientCalls,
		"listOwnedAgents":     e.store.listOwnedAgentsCalls,
		"countOwnedAgents":    e.store.countOwnedAgentsCalls,
		"effectiveAgentLimit": e.store.effectiveAgentLimitCalls,
		"ensureAgentGrant":    e.store.ensureAgentGrantCalls,
	}
}

func TestAuthorizeMailOnlyScopeUsesHumanWithoutProvisioningAgent(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_mail_client_scope"
	env.addMailClient(t, clientID, "mcp:message.read mcp:mail.read mcp:mail.write")
	env.addHumanSession(t, "9700", "hum_LLLLLLLLLLLLLLLLLLLLLL", "mail-human@example.test")
	before := env.snapshotProvisioning()

	query := mailAuthorizeValues(testChallenge(t), clientID, "mcp:mail.read mcp:mail.write", "")
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"Mail Client", "mail-human@example.test", "mcp:mail.read", "mcp:mail.write"} {
		if !strings.Contains(body, want) {
			t.Fatalf("mail-only consent page missing %q: %s", want, body)
		}
	}
	for _, forbidden := range []string{"将要使用的 Agent", "自动创建", "尚未创建", "AGENT_QUOTA", "agent_id", "agt_"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("mail-only consent page must not mention %q: %s", forbidden, body)
		}
	}
	tokenValue := env.consentTokenFor(t, query)
	rec := env.authorizePOST(t, query, url.Values{"consent": {"approve"}, "consent_token": {tokenValue}})
	code := authorizeCodeFromRedirect(t, rec)

	after := env.snapshotProvisioning()
	if after["accounts"] != before["accounts"] || after["agentOwners"] != before["agentOwners"] || after["bindings"] != before["bindings"] {
		t.Fatalf("mail-only authorization provisioned rows: before=%v after=%v", before, after)
	}
	if after["findAgentForClient"] != before["findAgentForClient"] || after["listOwnedAgents"] != before["listOwnedAgents"] || after["countOwnedAgents"] != before["countOwnedAgents"] || after["effectiveAgentLimit"] != before["effectiveAgentLimit"] || after["ensureAgentGrant"] != before["ensureAgentGrant"] {
		t.Fatalf("mail-only authorization touched Agent provisioning paths: before=%v after=%v", before, after)
	}
	if owned := env.agentsOwnedBy("9700"); len(owned) != 0 {
		t.Fatalf("mail-only authorization created agents: %+v", owned)
	}
	stored := env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != "9700" || stored.ActAccountID != "" || stored.Scope != "mcp:mail.read mcp:mail.write" {
		t.Fatalf("stored code = %+v", stored)
	}
	consent, ok := env.store.consents["9700|"+clientID]
	if !ok || consent.AccountID != "9700" || consent.ActAccountID != "" || consent.Scope != "mcp:mail.read mcp:mail.write" {
		t.Fatalf("human consent = %+v ok=%v", consent, ok)
	}

	exchanged := env.exchangeCodeFor(t, clientID, "", code, testVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", exchanged.Code, exchanged.Body.String())
	}
	response := decodeJSONResponse(t, exchanged)
	accessToken := response["access_token"].(string)
	claims, err := env.tokens.Validate(accessToken)
	if err != nil {
		t.Fatalf("validate access token: %v", err)
	}
	if claims.Kind() != "human" || claims.UserID != env.humanPublicID || claims.PublicUserID != env.humanPublicID || claims.ActSubject != "" {
		t.Fatalf("human access claims = %+v", claims)
	}
	if claims.ClientID != clientID || claims.Audience != env.cfg.ResourceURL || claims.Issuer != env.cfg.IssuerURL || claims.Scope != "mcp:mail.read mcp:mail.write" {
		t.Fatalf("human access binding claims = %+v", claims)
	}
	row, err := env.store.FindToken(context.Background(), hashOpaqueToken(accessToken))
	if err != nil || row.AccountID != "9700" || row.TokenType != store.TokenTypeAccess {
		t.Fatalf("stored human access row = %+v err=%v", row, err)
	}

	refreshToken := response["refresh_token"].(string)
	refreshForm := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshToken},
	}
	refreshed := env.tokenRequest(t, refreshForm, false)
	if refreshed.Code != http.StatusOK {
		t.Fatalf("refresh status = %d body=%s", refreshed.Code, refreshed.Body.String())
	}
	refreshBody := decodeJSONResponse(t, refreshed)
	newAccess := refreshBody["access_token"].(string)
	newRefresh := refreshBody["refresh_token"].(string)
	if newAccess == accessToken || newRefresh == refreshToken {
		t.Fatal("refresh must rotate both tokens")
	}
	refreshedClaims, err := env.tokens.Validate(newAccess)
	if err != nil {
		t.Fatalf("validate refreshed access: %v", err)
	}
	if refreshedClaims.Kind() != "human" || refreshedClaims.UserID != env.humanPublicID || refreshedClaims.PublicUserID != env.humanPublicID {
		t.Fatalf("refreshed claims = %+v", refreshedClaims)
	}
	oldRefreshRow, err := env.store.FindToken(context.Background(), hashOpaqueToken(refreshToken))
	if err != nil || oldRefreshRow.RevokedAt == nil {
		t.Fatalf("old refresh token must be revoked: %+v err=%v", oldRefreshRow, err)
	}
	newAccessRow, err := env.store.FindToken(context.Background(), hashOpaqueToken(newAccess))
	if err != nil || newAccessRow.AccountID != "9700" {
		t.Fatalf("new access row = %+v err=%v", newAccessRow, err)
	}
}

func TestAuthorizeMailOnlyResourceHostUsesHumanAndNarrowsStaleAllScope(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_mail_client_resource"
	env.addMailClient(t, clientID, "mcp:message.read mcp:mail.read mcp:mail.write")
	env.addHumanSession(t, "9701", "hum_MMMMMMMMMMMMMMMMMMMMMM", "mail-resource@example.test")
	before := env.snapshotProvisioning()

	// Stale client asks for all scopes but points resource at the mail endpoint.
	query := mailAuthorizeValues(testChallenge(t), clientID, "mcp:message.read mcp:mail.read", "https://mail.agtim.io")
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	if strings.Contains(body, "mcp:message.read") || !strings.Contains(body, "mcp:mail.read") {
		t.Fatalf("mail-only page must advertise only mail scopes: %s", body)
	}
	if strings.Contains(body, "将要使用的 Agent") || strings.Contains(body, "自动创建") {
		t.Fatalf("mail-only resource page rendered Agent provisioning text: %s", body)
	}
	if !strings.Contains(body, `name="resource" value="https://mail.agtim.io"`) {
		t.Fatalf("mail-only page must carry the resource binding: %s", body)
	}
	rec := env.authorizePOST(t, query, url.Values{"consent": {"approve"}})
	code := authorizeCodeFromRedirect(t, rec)
	stored := env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != "9701" || stored.ActAccountID != "" || stored.Scope != "mcp:mail.read" {
		t.Fatalf("stored resource code = %+v", stored)
	}
	if after := env.snapshotProvisioning(); after["accounts"] != before["accounts"] || after["agentOwners"] != before["agentOwners"] || after["bindings"] != before["bindings"] || after["ensureAgentGrant"] != before["ensureAgentGrant"] {
		t.Fatalf("resource mail-only flow provisioned rows: before=%v after=%v", before, after)
	}
	exchanged := env.exchangeCodeFor(t, clientID, "", code, testVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", exchanged.Code, exchanged.Body.String())
	}
	claims, err := env.tokens.Validate(decodeJSONResponse(t, exchanged)["access_token"].(string))
	if err != nil {
		t.Fatalf("validate token: %v", err)
	}
	if claims.Kind() != "human" || claims.UserID != env.humanPublicID || claims.Scope != "mcp:mail.read" {
		t.Fatalf("resource human claims = %+v", claims)
	}

	// An empty requested scope + mail-only resource also takes the human flow.
	env.addHumanSession(t, "9702", "hum_NNNNNNNNNNNNNNNNNNNNNN", "mail-default@example.test")
	defaultQuery := mailAuthorizeValues(testChallenge(t), clientID, "", "https://mail.agtim.io/mcp")
	defaultPage := env.authorizeGET(t, defaultQuery)
	if defaultPage.Code != http.StatusOK || strings.Contains(defaultPage.Body.String(), "自动创建") {
		t.Fatalf("resource default-scope page = %d body=%s", defaultPage.Code, defaultPage.Body.String())
	}
	rec = env.authorizePOST(t, defaultQuery, url.Values{"consent": {"approve"}})
	code = authorizeCodeFromRedirect(t, rec)
	stored = env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != "9702" || !strings.HasPrefix(stored.Scope, "mcp:mail.") || strings.Contains(stored.Scope, "mcp:message") {
		t.Fatalf("resource default stored code = %+v", stored)
	}
}

func TestAuthorizeConsentTokenBindsResource(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_mail_client_csrf"
	env.addMailClient(t, clientID, "mcp:mail.read")
	env.addHumanSession(t, "9703", "hum_OOOOOOOOOOOOOOOOOOOOOO", "mail-csrf@example.test")
	query := mailAuthorizeValues(testChallenge(t), clientID, "mcp:mail.read", "https://mail.agtim.io")
	tokenValue := env.consentTokenFor(t, query)
	rec := env.authorizePOSTRaw(t, query, url.Values{
		"consent":       {"approve"},
		"consent_token": {tokenValue},
		"resource":      {"https://agtim.io"},
	}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("tampered resource status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(env.store.codes) != 0 {
		t.Fatalf("tampered resource minted a code: %+v", env.store.codes)
	}
}

func TestAuthorizeEmptyDefaultScopeWithoutResourceKeepsAgentFlow(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_mail_client_default"
	env.addMailClient(t, clientID, "mcp:mail.read mcp:mail.write")
	env.addHumanSession(t, "9704", "hum_PPPPPPPPPPPPPPPPPPPPPP", "mail-agent-flow@example.test")
	query := mailAuthorizeValues(testChallenge(t), clientID, "", "")
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "创建一个新 Agent") {
		t.Fatalf("empty default scope without resource must keep Agent flow: %d body=%s", page.Code, page.Body.String())
	}
	rec := env.authorizePOST(t, query, url.Values{"consent": {"approve"}, "agent_id": {agentChoiceCreate}})
	code := authorizeCodeFromRedirect(t, rec)
	agents := env.agentsOwnedBy("9704")
	if len(agents) != 1 {
		t.Fatalf("empty default scope without resource agents = %d, want 1", len(agents))
	}
	stored := env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != agents[0].AccountID || stored.ActAccountID != "9704" {
		t.Fatalf("full flow stored code = %+v", stored)
	}
	exchanged := env.exchangeCodeFor(t, clientID, "", code, testVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", exchanged.Code, exchanged.Body.String())
	}
	claims, err := env.tokens.Validate(decodeJSONResponse(t, exchanged)["access_token"].(string))
	if err != nil || claims.Kind() != "agent" || claims.UserID != agents[0].PublicID || claims.ActSubject != env.humanPublicID {
		t.Fatalf("full flow agent claims = %+v err=%v", claims, err)
	}
}

func TestTokenEndpointRejectsHumanGrantsOutsideMailScopes(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_mail_client_reject"
	env.addMailClient(t, clientID, "mcp:message.read mcp:mail.read")
	env.addHumanSession(t, "9705", "hum_QQQQQQQQQQQQQQQQQQQQQQ", "mail-reject@example.test")

	code := "agco_human_non_mail"
	env.store.mu.Lock()
	env.store.codes[hashOpaqueToken(code)] = &store.AuthorizationCode{
		CodeHash:      hashOpaqueToken(code),
		ClientID:      clientID,
		AccountID:     "9705",
		RedirectURI:   testRedirectURI,
		CodeChallenge: testChallenge(t),
		Scope:         "mcp:message.read",
		ExpiresAt:     time.Now().UTC().Add(time.Minute),
	}
	env.store.mu.Unlock()
	rec := env.exchangeCodeFor(t, clientID, "", code, testVerifier)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "unauthorized_client" {
		t.Fatalf("human non-mail code exchange = %d body=%s", rec.Code, rec.Body.String())
	}

	refreshRaw := "agtr_human_non_mail"
	env.store.mu.Lock()
	env.store.tokens[hashOpaqueToken(refreshRaw)] = &store.Token{
		TokenHash: hashOpaqueToken(refreshRaw),
		TokenType: store.TokenTypeRefresh,
		AccountID: "9705",
		ClientID:  clientID,
		Scope:     "mcp:message.read",
		Audience:  env.cfg.ResourceURL,
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}
	env.store.mu.Unlock()
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshRaw},
	}
	refreshRec := env.tokenRequest(t, form, false)
	if refreshRec.Code != http.StatusBadRequest || decodeJSONResponse(t, refreshRec)["error"] != "unauthorized_client" {
		t.Fatalf("human non-mail refresh = %d body=%s", refreshRec.Code, refreshRec.Body.String())
	}
}

func TestProtectedResourceMetadataMailOnlyHostAdvertisesMailScopes(t *testing.T) {
	env := newTestEnv(t)
	for _, tc := range []struct {
		host        string
		resource    string
		name        string
		wantMessage bool
	}{
		{host: "mail.agtim.io", resource: "https://mail.agtim.io", name: "Agent Mail MCP gateway", wantMessage: false},
		{host: "agtim.io", resource: env.cfg.ResourceURL, name: "agents_im MCP gateway", wantMessage: true},
	} {
		req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		env.server.Handler(nil).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s metadata status = %d", tc.host, rec.Code)
		}
		body := decodeJSONResponse(t, rec)
		if body["resource"] != tc.resource || body["resource_name"] != tc.name {
			t.Fatalf("%s metadata resource/name = %v/%v", tc.host, body["resource"], body["resource_name"])
		}
		scopes, _ := body["scopes_supported"].([]any)
		seenMessage := false
		for _, value := range scopes {
			if value == "mcp:message.read" {
				seenMessage = true
			}
			if !tc.wantMessage && value != "mcp:mail.read" && value != "mcp:mail.write" {
				t.Fatalf("%s metadata advertises non-mail scope %v", tc.host, value)
			}
		}
		if seenMessage != tc.wantMessage {
			t.Fatalf("%s metadata message scope seen=%v want=%v scopes=%v", tc.host, seenMessage, tc.wantMessage, scopes)
		}
	}
}
