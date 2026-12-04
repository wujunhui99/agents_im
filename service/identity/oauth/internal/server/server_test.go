package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

// fakeStore is the in-memory Store used by the OAuth handler tests.
type fakeStore struct {
	mu          sync.Mutex
	clients     map[string]*store.Client
	credentials map[string]*store.Credential
	accounts    map[string]*store.Account
	logins      map[string]*store.AgentLogin
	codes       map[string]*store.AuthorizationCode
	tokens      map[string]*store.Token
	consents    map[string]string
	identities  map[string]*store.Identity
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		clients:     map[string]*store.Client{},
		credentials: map[string]*store.Credential{},
		accounts:    map[string]*store.Account{},
		logins:      map[string]*store.AgentLogin{},
		codes:       map[string]*store.AuthorizationCode{},
		tokens:      map[string]*store.Token{},
		consents:    map[string]string{},
		identities:  map[string]*store.Identity{},
	}
}

func (f *fakeStore) Ping(context.Context) error { return nil }

func (f *fakeStore) FindClient(_ context.Context, clientID string) (*store.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	client, ok := f.clients[clientID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *client
	return &copied, nil
}

func (f *fakeStore) CreateClient(_ context.Context, client store.Client) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.clients[client.ClientID]; exists {
		return fmt.Errorf("client %q already exists", client.ClientID)
	}
	copied := cloneClient(client)
	f.clients[client.ClientID] = &copied
	return nil
}

func (f *fakeStore) UpsertClientMetadata(_ context.Context, client store.Client) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if existing, ok := f.clients[client.ClientID]; ok && existing.Source != store.ClientSourceCIMD {
		return fmt.Errorf("client %q already exists with source %q", client.ClientID, existing.Source)
	}
	copied := cloneClient(client)
	f.clients[client.ClientID] = &copied
	return nil
}

func (f *fakeStore) FindCredential(_ context.Context, clientID string) (*store.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	credential, ok := f.credentials[clientID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *credential
	return &copied, nil
}

func (f *fakeStore) FindAccount(_ context.Context, accountID string) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	account, ok := f.accounts[accountID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *account
	return &copied, nil
}

func (f *fakeStore) FindAgentLogin(_ context.Context, email string) (*store.AgentLogin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	login, ok := f.logins[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *login
	return &copied, nil
}

func (f *fakeStore) UpsertConsent(_ context.Context, accountID, clientID, scopes string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consents[accountID+"|"+clientID] = scopes
	return nil
}

func (f *fakeStore) FindIdentity(_ context.Context, provider, subject string) (*store.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	identity, ok := f.identities[provider+"|"+subject]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *identity
	return &copied, nil
}

func (f *fakeStore) BindIdentity(_ context.Context, identity store.Identity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := identity.Provider + "|" + identity.Subject
	if _, exists := f.identities[key]; exists {
		return store.ErrConflict
	}
	for _, existing := range f.identities {
		if existing.Provider == identity.Provider && existing.AccountID == identity.AccountID {
			return store.ErrConflict
		}
	}
	copied := identity
	f.identities[key] = &copied
	return nil
}

func (f *fakeStore) TouchIdentity(_ context.Context, provider, subject, email string, emailVerified bool, picture string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	identity, ok := f.identities[provider+"|"+subject]
	if !ok {
		return store.ErrNotFound
	}
	identity.Email = email
	identity.EmailVerified = emailVerified
	identity.Picture = picture
	identity.LastLoginAt = &at
	return nil
}

func (f *fakeStore) SaveAuthorizationCode(_ context.Context, code store.AuthorizationCode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[code.CodeHash] = &code
	return nil
}

func (f *fakeStore) FindAuthorizationCode(_ context.Context, codeHash string) (*store.AuthorizationCode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, ok := f.codes[codeHash]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *code
	return &copied, nil
}

func (f *fakeStore) ConsumeCodeAndSaveTokens(_ context.Context, codeHash string, now time.Time, tokens []store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, ok := f.codes[codeHash]
	if !ok || code.UsedAt != nil || !now.Before(code.ExpiresAt) {
		return store.ErrNotFound
	}
	code.UsedAt = &now
	for _, item := range tokens {
		copied := item
		f.tokens[item.TokenHash] = &copied
	}
	return nil
}

func (f *fakeStore) SaveToken(_ context.Context, token store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := token
	f.tokens[token.TokenHash] = &copied
	return nil
}

func (f *fakeStore) FindToken(_ context.Context, tokenHash string) (*store.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found, ok := f.tokens[tokenHash]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *found
	return &copied, nil
}

func (f *fakeStore) RotateTokens(_ context.Context, oldRefreshHash string, now time.Time, tokens []store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	old, ok := f.tokens[oldRefreshHash]
	if !ok || old.RevokedAt != nil || !now.Before(old.ExpiresAt) {
		return store.ErrNotFound
	}
	old.RevokedAt = &now
	if len(tokens) > 0 {
		old.ReplacedByHash = tokens[0].TokenHash
	}
	for _, item := range tokens {
		copied := item
		f.tokens[item.TokenHash] = &copied
	}
	return nil
}

func (f *fakeStore) RevokeToken(_ context.Context, tokenHash string, now time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found, ok := f.tokens[tokenHash]
	if !ok || found.RevokedAt != nil {
		return false, nil
	}
	found.RevokedAt = &now
	return true, nil
}

const (
	testClientID    = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	testAccountID   = "1001"
	testSecret      = "agts_test_secret"
	testPassword    = "correct-horse"
	testRedirectURI = "https://client.example/callback"
)

type testEnv struct {
	server *Server
	store  *fakeStore
	tokens *token.HMACTokenManager
	cfg    config.Config
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	secretHash, err := bcrypt.GenerateFromPassword([]byte(testSecret), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt secret: %v", err)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt password: %v", err)
	}
	fake := newFakeStore()
	account := &store.Account{
		AccountID:     testAccountID,
		PublicID:      testClientID,
		Email:         "agent@example.test",
		DisplayName:   "Test Agent",
		AccountTypeDB: 2,
		EmailVerified: true,
	}
	fake.accounts[testAccountID] = account
	fake.credentials[testClientID] = &store.Credential{
		ClientID:   testClientID,
		AccountID:  testAccountID,
		SecretHash: string(secretHash),
		Scopes:     "mcp:message.read mcp:message.write mcp:group.read mcp:contact.read",
	}
	fake.clients[testClientID] = &store.Client{
		ClientID:                testClientID,
		AccountID:               testAccountID,
		ClientName:              "Test Agent",
		RedirectURIs:            []string{testRedirectURI},
		GrantTypes:              []string{"client_credentials", "authorization_code", "refresh_token"},
		Scopes:                  "mcp:message.read mcp:message.write mcp:group.read mcp:contact.read",
		TokenEndpointAuthMethod: store.AuthMethodClientSecretBasic,
		Source:                  store.ClientSourceAgent,
	}
	fake.logins["agent@example.test"] = &store.AgentLogin{
		Account:      *account,
		PasswordHash: string(passwordHash),
		PasswordAlgo: 1,
	}

	cfg := config.Config{
		Name:            "oauth",
		Host:            "127.0.0.1",
		Port:            8089,
		DataSource:      "postgres://test",
		IssuerURL:       "https://issuer.example",
		ResourceURL:     "https://mcp.example",
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 86400,
		AuthCodeTTL:     300,
		TokenAuth:       appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
	}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	return &testEnv{
		server: New(cfg, fake, tokens, log.New(io.Discard, "", 0)),
		store:  fake,
		tokens: tokens,
		cfg:    cfg,
	}
}

func (e *testEnv) tokenRequest(t *testing.T, form url.Values, basic bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(url.QueryEscape(testClientID), url.QueryEscape(testSecret))
	}
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) clientCredentialsForm() url.Values {
	return url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
	}
}

func decodeJSONResponse(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return payload
}

func TestClientCredentialsIssuesAgentToken(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("scope", "mcp:message.read")
	rec := env.tokenRequest(t, form, true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	body := decodeJSONResponse(t, rec)
	if body["token_type"] != "Bearer" || body["expires_in"].(float64) != 3600 {
		t.Fatalf("unexpected token response: %+v", body)
	}
	accessToken, _ := body["access_token"].(string)
	claims, err := env.tokens.Validate(accessToken)
	if err != nil {
		t.Fatalf("validate access token: %v", err)
	}
	if claims.UserID != testClientID || claims.ClientID != testClientID {
		t.Fatalf("sub/client_id = %q/%q", claims.UserID, claims.ClientID)
	}
	if claims.Kind() != "agent" || claims.Audience != "https://mcp.example" || claims.Scope != "mcp:message.read" {
		t.Fatalf("claims = %+v", claims)
	}
	if _, ok := env.store.tokens[hashOpaqueToken(accessToken)]; !ok {
		t.Fatal("access token hash was not persisted")
	}
	if body["refresh_token"] != nil {
		t.Fatal("client_credentials must not issue a refresh token")
	}
}

func TestClientCredentialsSupportsClientSecretPost(t *testing.T) {
	env := newTestEnv(t)
	rec := env.tokenRequest(t, env.clientCredentialsForm(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestClientCredentialsRejectsWrongSecretAndUnverifiedAgent(t *testing.T) {
	env := newTestEnv(t)

	wrong := env.clientCredentialsForm()
	wrong.Set("client_secret", "agts_wrong")
	rec := env.tokenRequest(t, wrong, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret status = %d", rec.Code)
	}
	if decodeJSONResponse(t, rec)["error"] != "invalid_client" {
		t.Fatalf("wrong secret error = %s", rec.Body.String())
	}
	if len(env.store.tokens) != 0 {
		t.Fatal("a failed client_credentials request must not persist a token")
	}

	unverified := newTestEnv(t)
	unverified.store.accounts[testAccountID].EmailVerified = false
	rec = unverified.tokenRequest(t, unverified.clientCredentialsForm(), false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "unauthorized_client" {
		t.Fatalf("unverified agent response = %d %s", rec.Code, rec.Body.String())
	}

	unknown := env.clientCredentialsForm()
	unknown.Set("client_id", "agt_BBBBBBBBBBBBBBBBBBBBBB")
	rec = env.tokenRequest(t, unknown, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown client status = %d", rec.Code)
	}
}

func TestClientCredentialsRejectsScopeOutsideGrant(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("scope", "mcp:message.read mcp:agent.manage")
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_scope" {
		t.Fatalf("scope response = %d %s", rec.Code, rec.Body.String())
	}
	if len(env.store.tokens) != 0 {
		t.Fatal("scope rejection must not persist a token")
	}
}

func TestUnsupportedGrantType(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("grant_type", "password")
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "unsupported_grant_type" {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
}

const testVerifier = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"

func testChallenge(t *testing.T) string {
	t.Helper()
	sum := sha256.Sum256([]byte(testVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeQuery(challenge string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testRedirectURI},
		"scope":                 {"mcp:message.read"},
		"state":                 {"state-123"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
}

func (e *testEnv) authorizeGET(t *testing.T, query url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil)
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) authorizePOST(t *testing.T, query, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	// POST /oauth/authorize carries its parameters in the form body.
	for key, values := range query {
		for _, value := range values {
			form.Add(key, value)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) issueCode(t *testing.T) (code string, state string) {
	t.Helper()
	challenge := testChallenge(t)
	rec := e.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"email":    {"agent@example.test"},
		"password": {testPassword},
		"consent":  {"approve"},
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if location.Query().Get("state") != "state-123" {
		t.Fatalf("state missing from redirect: %s", location)
	}
	return location.Query().Get("code"), location.Query().Get("state")
}

func (e *testEnv) exchangeCode(t *testing.T, code, verifier string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"code":          {code},
		"redirect_uri":  {testRedirectURI},
		"code_verifier": {verifier},
	}
	return e.tokenRequest(t, form, false)
}

func TestAuthorizationCodePKCEFlow(t *testing.T) {
	env := newTestEnv(t)

	page := env.authorizeGET(t, authorizeQuery(testChallenge(t)))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Authorize Test Agent") {
		t.Fatalf("authorize page = %d %s", page.Code, page.Body.String())
	}

	code, _ := env.issueCode(t)
	if code == "" {
		t.Fatal("authorization code missing from redirect")
	}
	if _, ok := env.store.consents[testAccountID+"|"+testClientID]; !ok {
		t.Fatal("consent was not recorded")
	}

	// A wrong verifier must not burn the code.
	wrong := env.exchangeCode(t, code, strings.Repeat("x", 50))
	if wrong.Code != http.StatusBadRequest || decodeJSONResponse(t, wrong)["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier response = %d %s", wrong.Code, wrong.Body.String())
	}
	if env.store.codes[hashOpaqueToken(code)].UsedAt != nil {
		t.Fatal("failed PKCE verification must not consume the code")
	}

	rec := env.exchangeCode(t, code, testVerifier)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONResponse(t, rec)
	if body["refresh_token"] == nil || body["access_token"] == nil {
		t.Fatalf("exchange response = %+v", body)
	}
	claims, err := env.tokens.Validate(body["access_token"].(string))
	if err != nil || claims.Scope != "mcp:message.read" {
		t.Fatalf("access claims = %+v err=%v", claims, err)
	}

	// One-time code: a second exchange is invalid_grant.
	replay := env.exchangeCode(t, code, testVerifier)
	if replay.Code != http.StatusBadRequest || decodeJSONResponse(t, replay)["error"] != "invalid_grant" {
		t.Fatalf("code replay response = %d %s", replay.Code, replay.Body.String())
	}
}

func TestAuthorizeRejectsUnregisteredRedirectAndMissingPKCE(t *testing.T) {
	env := newTestEnv(t)

	bad := authorizeQuery(testChallenge(t))
	bad.Set("redirect_uri", "https://evil.example/callback")
	rec := env.authorizeGET(t, bad)
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	noPKCE := authorizeQuery("")
	rec = env.authorizeGET(t, noPKCE)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "PKCE") {
		t.Fatalf("missing PKCE = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAuthorizeRejectsWrongPasswordAndWrongAgent(t *testing.T) {
	env := newTestEnv(t)
	challenge := testChallenge(t)

	rec := env.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"email": {"agent@example.test"}, "password": {"nope"}, "consent": {"approve"},
	})
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("Location") != "" {
		t.Fatalf("wrong password = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	// A second agent with its own client must not authorize testClientID.
	otherID := "agt_CCCCCCCCCCCCCCCCCCCCCC"
	env.store.accounts["2002"] = &store.Account{
		AccountID: "2002", PublicID: otherID, Email: "other@example.test", AccountTypeDB: 2, EmailVerified: true,
	}
	passwordHash, _ := bcrypt.GenerateFromPassword([]byte("other-pass"), bcrypt.MinCost)
	env.store.logins["other@example.test"] = &store.AgentLogin{
		Account: *env.store.accounts["2002"], PasswordHash: string(passwordHash),
	}
	rec = env.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"email": {"other@example.test"}, "password": {"other-pass"}, "consent": {"approve"},
	})
	if rec.Code != http.StatusForbidden || rec.Header().Get("Location") != "" {
		t.Fatalf("other agent = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAuthorizeDeclinedConsentRedirectsWithAccessDenied(t *testing.T) {
	env := newTestEnv(t)
	rec := env.authorizePOST(t, authorizeQuery(testChallenge(t)), url.Values{
		"email": {"agent@example.test"}, "password": {testPassword},
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("declined consent status = %d", rec.Code)
	}
	location, _ := url.Parse(rec.Header().Get("Location"))
	if location.Query().Get("error") != "access_denied" || location.Query().Get("state") != "state-123" {
		t.Fatalf("declined consent redirect = %s", location)
	}
}

func TestRefreshTokenRotation(t *testing.T) {
	env := newTestEnv(t)
	code, _ := env.issueCode(t)
	exchange := env.exchangeCode(t, code, testVerifier)
	body := decodeJSONResponse(t, exchange)
	refreshToken := body["refresh_token"].(string)

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"refresh_token": {refreshToken},
	}
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh status = %d body=%s", rec.Code, rec.Body.String())
	}
	rotated := decodeJSONResponse(t, rec)
	if rotated["refresh_token"] == refreshToken {
		t.Fatal("refresh token must rotate")
	}

	// The old refresh token is revoked by the rotation.
	replay := env.tokenRequest(t, form, false)
	if replay.Code != http.StatusBadRequest || decodeJSONResponse(t, replay)["error"] != "invalid_grant" {
		t.Fatalf("old refresh replay = %d %s", replay.Code, replay.Body.String())
	}

	// The new refresh token still works.
	form.Set("refresh_token", rotated["refresh_token"].(string))
	if rec := env.tokenRequest(t, form, false); rec.Code != http.StatusOK {
		t.Fatalf("rotated refresh status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRefreshTokenRejectsNarrowingOutsideGrant(t *testing.T) {
	env := newTestEnv(t)
	code, _ := env.issueCode(t)
	body := decodeJSONResponse(t, env.exchangeCode(t, code, testVerifier))
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"refresh_token": {body["refresh_token"].(string)},
		"scope":         {"mcp:agent.manage"},
	}
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_scope" {
		t.Fatalf("refresh scope response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRevokeUnknownTokenIsOkAndKnownTokenIsRevoked(t *testing.T) {
	env := newTestEnv(t)

	unknown := url.Values{"client_id": {testClientID}, "client_secret": {testSecret}, "token": {"nope"}}
	rec := env.tokenRequestWithPath(t, "/oauth/revoke", unknown)
	if rec.Code != http.StatusOK {
		t.Fatalf("unknown token revoke status = %d body=%s", rec.Code, rec.Body.String())
	}

	issued := decodeJSONResponse(t, env.tokenRequest(t, env.clientCredentialsForm(), false))
	accessToken := issued["access_token"].(string)
	revoke := url.Values{"client_id": {testClientID}, "client_secret": {testSecret}, "token": {accessToken}}
	rec = env.tokenRequestWithPath(t, "/oauth/revoke", revoke)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	stored, err := env.store.FindToken(context.Background(), hashOpaqueToken(accessToken))
	if err != nil || stored.RevokedAt == nil {
		t.Fatalf("access token not revoked: %+v err=%v", stored, err)
	}
}

func (e *testEnv) tokenRequestWithPath(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func TestExpiredCodeAndRefreshTokenAreRejected(t *testing.T) {
	env := newTestEnv(t)
	challenge := testChallenge(t)
	rec := env.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"email": {"agent@example.test"}, "password": {testPassword}, "consent": {"approve"},
	})
	location, _ := url.Parse(rec.Header().Get("Location"))
	code := location.Query().Get("code")

	// Move the clock past the 5-minute code lifetime.
	env.server.now = func() time.Time { return time.Now().UTC().Add(10 * time.Minute) }
	expired := env.exchangeCode(t, code, testVerifier)
	if expired.Code != http.StatusBadRequest || decodeJSONResponse(t, expired)["error"] != "invalid_grant" {
		t.Fatalf("expired code = %d %s", expired.Code, expired.Body.String())
	}

	// A refresh token past its lifetime is rejected too.
	env2 := newTestEnv(t)
	code2, _ := env2.issueCode(t)
	body := decodeJSONResponse(t, env2.exchangeCode(t, code2, testVerifier))
	env2.server.now = func() time.Time { return time.Now().UTC().Add(48 * time.Hour) }
	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {testClientID},
		"client_secret": {testSecret}, "refresh_token": {body["refresh_token"].(string)},
	}
	if rec := env2.tokenRequest(t, form, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("expired refresh = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWellKnownMetadata(t *testing.T) {
	t.Setenv("OAUTH_CIMD_ENABLED", "true")
	env := newTestEnv(t)
	mux := env.server.Handler(nil)

	for path, want := range map[string]string{
		"/.well-known/oauth-authorization-server": "authorization_endpoint",
		"/.well-known/oauth-protected-resource":   "authorization_servers",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
		body := decodeJSONResponse(t, rec)
		if _, ok := body[want]; !ok {
			t.Fatalf("%s missing %q: %v", path, want, body)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	body := decodeJSONResponse(t, rec)
	if body["issuer"] != "https://issuer.example" {
		t.Fatalf("issuer = %v", body["issuer"])
	}
	if body["token_endpoint"] != "https://issuer.example/oauth/token" {
		t.Fatalf("token_endpoint = %v", body["token_endpoint"])
	}
	if body["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("code_challenge_methods_supported = %v", body["code_challenge_methods_supported"])
	}
	if body["registration_endpoint"] != "https://issuer.example/oauth/register" {
		t.Fatalf("registration_endpoint = %v", body["registration_endpoint"])
	}
	if body["client_id_metadata_document_supported"] != true {
		t.Fatalf("client_id_metadata_document_supported = %v", body["client_id_metadata_document_supported"])
	}
	methods := body["token_endpoint_auth_methods_supported"].([]any)
	foundNone := false
	for _, method := range methods {
		if method == "none" {
			foundNone = true
		}
	}
	if !foundNone {
		t.Fatalf("token_endpoint_auth_methods_supported = %v, want none", methods)
	}
}
