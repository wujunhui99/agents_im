package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

func (e *testEnv) register(t *testing.T, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	switch value := payload.(type) {
	case string:
		body = []byte(value)
	case []byte:
		body = value
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal registration body: %v", err)
		}
		body = encoded
	}
	request := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/register", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(recorder, request)
	return recorder
}

// authorizeClient drives the browser-side consent form for an arbitrary client
// and returns the authorization code.
func (e *testEnv) authorizeClient(t *testing.T, clientID, redirectURI, scopes string) (code string) {
	t.Helper()
	return e.authorizeClientWithAgent(t, clientID, redirectURI, scopes, agentChoiceCreate)
}

// authorizeClientWithAgent is authorizeClient with an explicit Agent choice
// (agentChoiceCreate for a new owned Agent, otherwise the selected agt_ id).
func (e *testEnv) authorizeClientWithAgent(t *testing.T, clientID, redirectURI, scopes, agentChoice string) (code string) {
	t.Helper()
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {scopes},
		"state":                 {"dynamic-state"},
		"code_challenge":        {testChallenge(t)},
		"code_challenge_method": {"S256"},
	}
	page := e.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	recorder := e.authorizePOST(t, query, url.Values{
		"consent":  {"approve"},
		"agent_id": {agentChoice},
	})
	if recorder.Code != http.StatusFound {
		t.Fatalf("authorize POST = %d body=%s", recorder.Code, recorder.Body.String())
	}
	location, err := url.Parse(recorder.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse authorize redirect: %v", err)
	}
	if location.Query().Get("state") != "dynamic-state" {
		t.Fatalf("state missing from redirect: %s", location)
	}
	return location.Query().Get("code")
}

func TestDynamicClientRegistrationCodexStylePublicClient(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "http://127.0.0.1:1455/callback"

	recorder := env.register(t, map[string]any{
		"redirect_uris":              []string{redirectURI},
		"client_name":                "Codex CLI",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      "mcp:message.read mcp:message.write",
		"software_id":                "codex-cli",
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("register = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	body := decodeJSONResponse(t, recorder)
	clientID, _ := body["client_id"].(string)
	if !strings.HasPrefix(clientID, "mcp_") {
		t.Fatalf("client_id = %q, want mcp_ prefix", clientID)
	}
	if _, ok := body["client_secret"]; ok {
		t.Fatalf("public client must not receive a client_secret: %v", body)
	}
	if body["client_id_issued_at"].(float64) <= 0 {
		t.Fatalf("client_id_issued_at = %v", body["client_id_issued_at"])
	}
	if body["token_endpoint_auth_method"] != "none" || body["scope"] != "mcp:message.read mcp:message.write" {
		t.Fatalf("registration response = %+v", body)
	}
	if got := body["redirect_uris"].([]any)[0]; got != redirectURI {
		t.Fatalf("redirect_uris = %v", body["redirect_uris"])
	}

	stored, err := env.store.FindClient(context.Background(), clientID)
	if err != nil {
		t.Fatalf("registered client missing: %v", err)
	}
	if stored.Source != store.ClientSourceDCR || stored.AccountID != "" || !stored.IsPublic() {
		t.Fatalf("stored dynamic client = %+v", stored)
	}
	if stored.ClientSecretHash != "" {
		t.Fatal("public client must not persist a secret hash")
	}

	code := env.authorizeClient(t, clientID, redirectURI, "mcp:message.read")
	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {testVerifier},
	}, false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("token exchange = %d body=%s", recorder.Code, recorder.Body.String())
	}
	tokenBody := decodeJSONResponse(t, recorder)
	claims, err := env.tokens.Validate(tokenBody["access_token"].(string))
	if err != nil {
		t.Fatalf("validate access token: %v", err)
	}
	if got := env.store.clients[clientID].AccountID; got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q, want empty", got)
	}
	bound := env.store.boundAgentFor(env.humanAccountID, clientID)
	if bound == "" || bound == testAccountID {
		t.Fatalf("DCR per-owner binding = %q, want a newly provisioned owned agent", bound)
	}
	if claims.ClientID != clientID || claims.UserID != env.store.accounts[bound].PublicID || claims.Scope != "mcp:message.read" {
		t.Fatalf("claims = %+v", claims)
	}

	// A public client refreshes with PKCE-less (but client-bound) refresh tokens.
	refresh := tokenBody["refresh_token"].(string)
	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refresh},
	}, false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestDynamicClientRegistrationConfidentialClient(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "https://app.example/callback"

	recorder := env.register(t, map[string]any{
		"redirect_uris":              []string{redirectURI},
		"client_name":                "Confidential Client",
		"token_endpoint_auth_method": "client_secret_post",
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("register = %d body=%s", recorder.Code, recorder.Body.String())
	}
	body := decodeJSONResponse(t, recorder)
	clientID := body["client_id"].(string)
	clientSecret, _ := body["client_secret"].(string)
	if !strings.HasPrefix(clientSecret, "mcps_") {
		t.Fatalf("client_secret = %q", clientSecret)
	}
	if expires, ok := body["client_secret_expires_at"]; !ok || expires.(float64) != 0 {
		t.Fatalf("client_secret_expires_at = %v", body["client_secret_expires_at"])
	}

	stored, err := env.store.FindClient(context.Background(), clientID)
	if err != nil {
		t.Fatalf("registered client missing: %v", err)
	}
	if stored.Source != store.ClientSourceDCR || stored.IsPublic() {
		t.Fatalf("stored client = %+v", stored)
	}
	if stored.ClientSecretHash == clientSecret {
		t.Fatal("client secret must be stored as a hash, not plaintext")
	}
	if bcrypt.CompareHashAndPassword([]byte(stored.ClientSecretHash), []byte(clientSecret)) != nil {
		t.Fatal("stored hash does not verify the returned secret")
	}

	code := env.authorizeClient(t, clientID, redirectURI, "mcp:message.read")
	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {testVerifier},
	}
	if recorder := env.tokenRequest(t, tokenForm, false); recorder.Code != http.StatusOK {
		t.Fatalf("confidential token exchange = %d body=%s", recorder.Code, recorder.Body.String())
	}

	// Wrong or missing secret is invalid_client (not invalid_grant).
	wrong := url.Values{}
	for key, values := range tokenForm {
		wrong[key] = append([]string(nil), values...)
	}
	wrong.Set("client_secret", "mcps_wrong")
	recorder = env.tokenRequest(t, wrong, false)
	if recorder.Code != http.StatusUnauthorized || decodeJSONResponse(t, recorder)["error"] != "invalid_client" {
		t.Fatalf("wrong secret = %d body=%s", recorder.Code, recorder.Body.String())
	}
	missing := url.Values{}
	for key, values := range tokenForm {
		missing[key] = append([]string(nil), values...)
	}
	missing.Del("client_secret")
	recorder = env.tokenRequest(t, missing, false)
	if recorder.Code != http.StatusUnauthorized || decodeJSONResponse(t, recorder)["error"] != "invalid_client" {
		t.Fatalf("missing secret = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestDynamicClientRegistrationRejectsInvalidMetadata(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name   string
		body   any
		status int
		code   string
	}{
		{
			name:   "missing redirect_uris",
			body:   map[string]any{"client_name": "No Redirect"},
			status: http.StatusBadRequest,
			code:   "invalid_redirect_uri",
		},
		{
			name:   "http non-loopback redirect",
			body:   map[string]any{"redirect_uris": []string{"http://evil.example/callback"}},
			status: http.StatusBadRequest,
			code:   "invalid_redirect_uri",
		},
		{
			name:   "redirect with fragment",
			body:   map[string]any{"redirect_uris": []string{"https://app.example/callback#fragment"}},
			status: http.StatusBadRequest,
			code:   "invalid_redirect_uri",
		},
		{
			name: "client_credentials grant",
			body: map[string]any{
				"redirect_uris": []string{"https://app.example/callback"},
				"grant_types":   []string{"client_credentials"},
			},
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
		{
			name: "implicit response type",
			body: map[string]any{
				"redirect_uris":  []string{"https://app.example/callback"},
				"response_types": []string{"token"},
			},
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
		{
			name: "unsupported auth method",
			body: map[string]any{
				"redirect_uris":              []string{"https://app.example/callback"},
				"token_endpoint_auth_method": "private_key_jwt",
			},
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
		{
			name: "unknown scope",
			body: map[string]any{
				"redirect_uris": []string{"https://app.example/callback"},
				"scope":         "mcp:message.read mcp:root",
			},
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
		{
			name: "relative client_uri",
			body: map[string]any{
				"redirect_uris": []string{"https://app.example/callback"},
				"client_uri":    "not-a-url",
			},
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
		{
			name:   "malformed json",
			body:   `{"redirect_uris":`,
			status: http.StatusBadRequest,
			code:   "invalid_client_metadata",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := env.register(t, testCase.body)
			if recorder.Code != testCase.status {
				t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
			}
			if got := decodeJSONResponse(t, recorder)["error"]; got != testCase.code {
				t.Fatalf("error = %v, want %s", got, testCase.code)
			}
		})
	}

	for _, redirectURI := range []string{
		"http://localhost:1455/callback",
		"http://localhost/callback",
		"http://127.0.0.1:1455/callback",
		"https://app.example/callback",
	} {
		recorder := env.register(t, map[string]any{"redirect_uris": []string{redirectURI}})
		if recorder.Code != http.StatusCreated {
			t.Fatalf("redirect %q rejected: %d %s", redirectURI, recorder.Code, recorder.Body.String())
		}
	}
}

func TestDynamicPublicClientRequiresPKCE(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "http://127.0.0.1:1455/callback"
	recorder := env.register(t, map[string]any{
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": "none",
	})
	clientID := decodeJSONResponse(t, recorder)["client_id"].(string)

	query := url.Values{
		"response_type": {"code"},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"scope":         {"mcp:message.read"},
	}
	if recorder := env.authorizeGET(t, query); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing PKCE = %d body=%s", recorder.Code, recorder.Body.String())
	}

	query.Set("code_challenge", testChallenge(t))
	query.Set("code_challenge_method", "S256")
	recorder = env.authorizePOST(t, query, url.Values{
		"consent":  {"approve"},
		"agent_id": {agentChoiceCreate},
	})
	location, _ := url.Parse(recorder.Header().Get("Location"))
	code := location.Query().Get("code")
	if code == "" {
		t.Fatalf("authorize = %d body=%s", recorder.Code, recorder.Body.String())
	}

	// A wrong verifier fails; the code is not consumed.
	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {strings.Repeat("x", 50)},
	}, false)
	if recorder.Code != http.StatusBadRequest || decodeJSONResponse(t, recorder)["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if env.store.codes[hashOpaqueToken(code)].UsedAt != nil {
		t.Fatal("failed PKCE must not consume the code")
	}
}

func TestDynamicClientCannotUseClientCredentials(t *testing.T) {
	env := newTestEnv(t)
	recorder := env.register(t, map[string]any{
		"redirect_uris": []string{"https://app.example/callback"},
	})
	body := decodeJSONResponse(t, recorder)
	clientID := body["client_id"].(string)

	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {"anything"},
	}, false)
	if recorder.Code != http.StatusUnauthorized || decodeJSONResponse(t, recorder)["error"] != "invalid_client" {
		t.Fatalf("dynamic client_credentials = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if len(env.store.tokens) != 0 {
		t.Fatal("rejected client_credentials must not issue a token")
	}
}

// Migration 034 backfilled oauth_clients for existing Agent credentials, but an
// Agent registered later may only have agent_credentials. client_credentials
// must keep working for that legacy shape.
func TestClientCredentialsAllowsLegacyAgentWithoutClientRow(t *testing.T) {
	env := newTestEnv(t)
	delete(env.store.clients, testClientID)
	recorder := env.tokenRequest(t, env.clientCredentialsForm(), false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("legacy agent client_credentials = %d body=%s", recorder.Code, recorder.Body.String())
	}
}
