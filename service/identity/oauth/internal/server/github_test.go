package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/github"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/github/githubtest"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

type githubEnv struct {
	server   *Server
	store    *fakeStore
	users    *fakeUsers
	sessions *recordingSessions
	fake     *githubtest.Server
	cfg      config.Config
	login    *token.HMACTokenManager
}

func newGitHubEnv(t *testing.T) *githubEnv {
	t.Helper()
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.RedirectURL = "https://app.example.test/auth/github/callback"

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })

	provider, err := github.NewProvider(github.Config{
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
		CompleteURL:  "https://app.example.test/auth/github/complete",
		AuthorizeURL: fake.AuthorizeURL(),
		TokenURL:     fake.TokenURL(),
		APIBaseURL:   fake.APIBaseURL(),
	})
	if err != nil {
		t.Fatalf("github.NewProvider: %v", err)
	}
	cfg := config.Config{
		Name: "oauth", Host: "127.0.0.1", Port: 8089, DataSource: "postgres://test",
		IssuerURL: "http://127.0.0.1:8089", ResourceURL: "http://127.0.0.1:8090",
		AccessTokenTTL: 3600, RefreshTokenTTL: 86400, AuthCodeTTL: 300,
		TokenAuth:    appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		SessionRedis: appconfig.RedisConfig{Addr: redisServer.Addr()},
		GitHub: config.GitHubOAuthConfig{
			ClientID:     fake.ClientID,
			ClientSecret: fake.ClientSecret,
			RedirectURL:  fake.RedirectURL,
			CompleteURL:  "https://app.example.test/auth/github/complete",
		},
	}
	loginTokens := token.NewHMACTokenManager("test-secret", time.Hour)
	users := newFakeUsers()
	sessions := newRecordingSessions()
	fakeStore := newFakeStore()
	server := New(cfg, fakeStore, token.NewHMACTokenManager("test-secret", time.Hour), log.New(io.Discard, "", 0),
		WithGitHub(provider, github.NewRedisStateStore(redisClient)),
		WithLoginTokens(loginTokens),
		WithSessions(sessions),
		WithUsers(users, users),
	)
	return &githubEnv{server: server, store: fakeStore, users: users, sessions: sessions, fake: fake, cfg: cfg, login: loginTokens}
}

func (e *githubEnv) handler() http.Handler { return e.server.Handler(nil) }

type githubStart struct {
	state    string
	cookie   *http.Cookie
	location *url.URL
}

func (e *githubEnv) start(t *testing.T) githubStart {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/auth/github/start", nil)
	rec := httptest.NewRecorder()
	e.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse start location: %v", err)
	}
	var cookie *http.Cookie
	for _, candidate := range rec.Result().Cookies() {
		if candidate.Name == githubStateCookie {
			cookie = candidate
		}
	}
	if cookie == nil {
		t.Fatal("start did not set the state cookie")
	}
	return githubStart{state: location.Query().Get("state"), cookie: cookie, location: location}
}

func (e *githubEnv) callback(t *testing.T, state, code string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	query := url.Values{"state": {state}, "code": {code}}
	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.handler().ServeHTTP(rec, req)
	return rec
}

func (e *githubEnv) completeLogin(t *testing.T) (githubStart, string) {
	t.Helper()
	start := e.start(t)
	rec := e.callback(t, start.state, e.fake.Code, start.cookie)
	code, errCode := callbackOutcome(t, rec)
	if errCode != "" {
		t.Fatalf("callback error = %q", errCode)
	}
	if code == "" {
		t.Fatal("callback did not return a login code")
	}
	return start, code
}

func (e *githubEnv) exchange(t *testing.T, code string) (*httptest.ResponseRecorder, *authData) {
	t.Helper()
	body := strings.NewReader(fmt.Sprintf(`{"code":%q}`, code))
	req := httptest.NewRequest(http.MethodPost, "/auth/github/exchange", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return rec, nil
	}
	var envelope struct {
		Code string          `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode exchange body: %v", err)
	}
	var data authData
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode auth data: %v", err)
	}
	return rec, &data
}

func TestGitHubNewEmailCreatesVerifiedHumanAndIdentity(t *testing.T) {
	env := newGitHubEnv(t)
	start, loginCode := env.completeLogin(t)

	// The provider tests assert the production github.com endpoint; here the
	// fake overrides the host, so only the path and query are meaningful.
	if start.location.Path != "/login/oauth/authorize" {
		t.Fatalf("authorize location = %s", start.location.Redacted())
	}
	query := start.location.Query()
	if query.Get("scope") != "read:user user:email" || query.Get("allow_signup") != "true" {
		t.Fatalf("unexpected authorization query: %s", start.location.RawQuery)
	}
	if query.Get("client_id") != env.fake.ClientID || query.Get("redirect_uri") != env.fake.RedirectURL {
		t.Fatalf("unexpected client/redirect: %s", start.location.RawQuery)
	}
	if cookie := start.cookie; !cookie.HttpOnly || cookie.Path != "/auth/github" {
		t.Fatalf("state cookie = %+v", cookie)
	}

	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1", len(env.users.createCalls))
	}
	if got := env.users.createCalls[0]; got.GetEmail() != "octocat@example.test" || got.GetAccountType() != "user" || got.GetEmailVerifiedAt() == "" {
		t.Fatalf("CreateUser request = %+v", got)
	}
	identity, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}
	if got := env.store.avatars[identity.AccountID]; got != env.fake.AvatarURL {
		t.Fatalf("first-login avatar = %q, want github avatar %q", got, env.fake.AvatarURL)
	}
	if identity.AccountID == "" || !identity.EmailVerified || identity.Picture != env.fake.AvatarURL {
		t.Fatalf("identity = %+v", identity)
	}

	rec, data := env.exchange(t, loginCode)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", rec.Code, rec.Body.String())
	}
	if data.Token == "" || data.Email != "octocat@example.test" || data.AccountType != "user" {
		t.Fatalf("auth payload = %+v", data)
	}
	if !strings.HasPrefix(data.UserID, "hum_") {
		t.Fatalf("user_id = %q, want public hum_ id", data.UserID)
	}
	claims, err := env.login.Parse(data.Token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.AuthProvider != "github" || claims.Kind() != "human" {
		t.Fatalf("token claims = %+v", claims)
	}
	if err := env.sessions.Validate(context.Background(), claims.UserID, claims.Device, claims.JTI); err != nil {
		t.Fatalf("session was not recorded: %v", err)
	}

	// Replaying the one-time login code must fail.
	replay, _ := env.exchange(t, loginCode)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed exchange status = %d, want 401", replay.Code)
	}
}

func TestGitHubExistingVerifiedHumanLinksWithoutCreating(t *testing.T) {
	env := newGitHubEnv(t)
	seed := env.users.addHuman("octocat@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "octocat@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}
	env.store.avatars[seed.GetUserId()] = "https://existing.example/avatar.png"

	_, loginCode := env.completeLogin(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0 for an existing human", len(env.users.createCalls))
	}
	if len(env.users.verifyCalls) != 0 {
		t.Fatalf("SetAccountEmailVerified calls = %d, want 0 for an already verified account", len(env.users.verifyCalls))
	}
	identity, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	if got := env.store.avatars[seed.GetUserId()]; got != "https://existing.example/avatar.png" {
		t.Fatalf("existing avatar was overwritten: %q", got)
	}
	_, data := env.exchange(t, loginCode)
	if data.UserID != seed.GetPublicUserId() {
		t.Fatalf("user_id = %q, want %q", data.UserID, seed.GetPublicUserId())
	}
}

func TestGitHubExistingUnverifiedHumanIsAutoVerified(t *testing.T) {
	env := newGitHubEnv(t)
	seed := env.users.addHuman("octocat@example.test", "user", false)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "octocat@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: false,
	}

	_, loginCode := env.completeLogin(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0", len(env.users.createCalls))
	}
	if len(env.users.verifyCalls) != 1 || env.users.verifyCalls[0] != "octocat@example.test" {
		t.Fatalf("verify calls = %+v, want one auto-verification", env.users.verifyCalls)
	}
	identity, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	_, data := env.exchange(t, loginCode)
	if data.Token == "" {
		t.Fatal("expected a login token")
	}
}

func TestGitHubAgentOnlyEmailCreatesHumanWithoutTouchingAgent(t *testing.T) {
	env := newGitHubEnv(t)
	agent := env.users.addAgent("octocat@example.test")

	_, loginCode := env.completeLogin(t)
	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1", len(env.users.createCalls))
	}
	if env.users.createCalls[0].GetAccountType() != "user" {
		t.Fatalf("created account_type = %q, want user", env.users.createCalls[0].GetAccountType())
	}
	identity, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}
	if identity.AccountID == agent.GetUserId() {
		t.Fatal("github identity must never bind to the same-email Agent account")
	}
	_, data := env.exchange(t, loginCode)
	if data.UserID == agent.GetPublicUserId() {
		t.Fatal("login returned the Agent account")
	}
}

func TestGitHubRejectsUnverifiedPrimaryEmail(t *testing.T) {
	cases := map[string][]githubtest.Email{
		"unverified primary": {
			{Email: "octocat@example.test", Primary: true, Verified: false},
		},
		"verified secondary only": {
			{Email: "octocat@example.test", Primary: true, Verified: false},
			{Email: "other@example.test", Primary: false, Verified: true},
		},
		"no email": {},
	}
	for name, emails := range cases {
		t.Run(name, func(t *testing.T) {
			env := newGitHubEnv(t)
			env.fake.Emails = emails
			start := env.start(t)
			rec := env.callback(t, start.state, env.fake.Code, start.cookie)
			if _, errCode := callbackOutcome(t, rec); errCode != "email_unverified" {
				t.Fatalf("error = %q, want email_unverified", errCode)
			}
			if len(env.users.createCalls) != 0 {
				t.Fatal("an unverified GitHub email must not create an account")
			}
		})
	}
}

func TestGitHubStateIsOneTimeAndCookieBound(t *testing.T) {
	env := newGitHubEnv(t)
	start := env.start(t)

	// Missing browser cookie: reject without consuming the Redis state.
	missingCookie := env.callback(t, start.state, env.fake.Code, nil)
	if _, errCode := callbackOutcome(t, missingCookie); errCode != "invalid_state" {
		t.Fatalf("missing cookie error = %q, want invalid_state", errCode)
	}
	ok := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, ok); errCode != "" {
		t.Fatalf("valid callback error = %q", errCode)
	}
	// Replaying the same state must fail even with the cookie attached.
	replay := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, replay); errCode != "invalid_state" {
		t.Fatalf("replayed state error = %q, want invalid_state", errCode)
	}
}

func TestGitHubRejectsMismatchedStateCookie(t *testing.T) {
	env := newGitHubEnv(t)
	start := env.start(t)
	wrong := &http.Cookie{Name: githubStateCookie, Value: "another-state"}
	rec := env.callback(t, start.state, env.fake.Code, wrong)
	if _, errCode := callbackOutcome(t, rec); errCode != "invalid_state" {
		t.Fatalf("error = %q, want invalid_state", errCode)
	}
	// The real state must still be usable: a cookie mismatch must not consume it.
	ok := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, ok); errCode != "" {
		t.Fatalf("valid callback error = %q", errCode)
	}
}

func TestGitHubCallbackAccessDenied(t *testing.T) {
	env := newGitHubEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?error=access_denied", nil)
	rec := httptest.NewRecorder()
	env.handler().ServeHTTP(rec, req)
	if _, errCode := callbackOutcome(t, rec); errCode != "access_denied" {
		t.Fatalf("error = %q, want access_denied", errCode)
	}
}

func TestGitHubExistingIdentitySecondLoginDoesNotDuplicate(t *testing.T) {
	env := newGitHubEnv(t)
	_, firstCode := env.completeLogin(t)
	if _, data := env.exchange(t, firstCode); data.Token == "" {
		t.Fatal("first login failed")
	}
	identityBefore, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}

	_, secondCode := env.completeLogin(t)
	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1 after a second login", len(env.users.createCalls))
	}
	if _, data := env.exchange(t, secondCode); data.Token == "" {
		t.Fatal("second login failed")
	}
	identityAfter, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil || identityAfter.AccountID != identityBefore.AccountID {
		t.Fatalf("identity changed: before=%+v after=%+v err=%v", identityBefore, identityAfter, err)
	}
}

func TestGitHubRejectsAccountAlreadyLinkedToAnotherSubject(t *testing.T) {
	env := newGitHubEnv(t)
	seed := env.users.addHuman("octocat@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "octocat@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}
	env.store.identities["github|another-github-subject"] = &store.Identity{
		Provider: "github", Subject: "another-github-subject", AccountID: seed.GetUserId(),
		Email: "octocat@example.test", EmailVerified: true,
	}

	start := env.start(t)
	rec := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, rec); errCode != "account_conflict" {
		t.Fatalf("error = %q, want account_conflict", errCode)
	}
	if len(env.users.createCalls) != 0 {
		t.Fatal("conflicting identity must not create a second human account")
	}
}

func TestGitHubUnconfiguredReturns503(t *testing.T) {
	fakeStore := newFakeStore()
	server := New(config.Config{
		Name: "oauth", DataSource: "postgres://test", IssuerURL: "https://issuer.example",
		ResourceURL: "https://mcp.example", TokenAuth: appconfig.JWTAuthConfig{AccessSecret: "test-secret"},
	}, fakeStore, token.NewHMACTokenManager("test-secret", time.Hour), log.New(io.Discard, "", 0))
	handler := server.Handler(nil)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/auth/github/start"},
		{http.MethodGet, "/auth/github/callback?code=x&state=y"},
		{http.MethodPost, "/auth/github/exchange"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"code":"x"}`)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s status = %d, want 503", tc.method, tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "SERVICE_UNAVAILABLE") {
			t.Fatalf("503 body = %s", rec.Body.String())
		}
	}
}

func TestGitHubExchangeRejectsMissingAndUnknownCode(t *testing.T) {
	env := newGitHubEnv(t)
	for _, body := range []string{`{}`, `{"code":"unknown"}`} {
		req := httptest.NewRequest(http.MethodPost, "/auth/github/exchange", strings.NewReader(body))
		rec := httptest.NewRecorder()
		env.handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
			t.Fatalf("body %s status = %d, want 400/401", body, rec.Code)
		}
	}
}

func TestGitHubRejectsReplayedAuthorizationCode(t *testing.T) {
	env := newGitHubEnv(t)
	env.fake.EnforceSingleUse = true

	first := env.start(t)
	if _, errCode := callbackOutcome(t, env.callback(t, first.state, env.fake.Code, first.cookie)); errCode != "" {
		t.Fatalf("first callback error = %q", errCode)
	}

	// A fresh state with the same (already used) authorization code must be
	// rejected by GitHub's token endpoint and surface as github_unavailable.
	second := env.start(t)
	replay := env.callback(t, second.state, env.fake.Code, second.cookie)
	if _, errCode := callbackOutcome(t, replay); errCode != "github_unavailable" {
		t.Fatalf("replayed code error = %q, want github_unavailable", errCode)
	}
	if env.fake.Exchanges() != 1 {
		t.Fatalf("successful token exchanges = %d, want 1", env.fake.Exchanges())
	}
}

func TestGitHubTokenEndpointFailureIsUnavailable(t *testing.T) {
	env := newGitHubEnv(t)
	env.fake.TokenStatus = http.StatusInternalServerError

	start := env.start(t)
	rec := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, rec); errCode != "github_unavailable" {
		t.Fatalf("error = %q, want github_unavailable", errCode)
	}
	if len(env.users.createCalls) != 0 {
		t.Fatal("a token-endpoint failure must not create an account")
	}
}

// TestGoogleAndGitHubShareAccountRules keeps the two providers on the same
// account-linking behaviour: the same email logs into the same human account
// regardless of which provider proved it.
func TestGoogleAndGitHubShareAccountRules(t *testing.T) {
	env := newGitHubEnv(t)
	seed := env.users.addHuman("octocat@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "octocat@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}
	// A Google identity already bound to the same human must not block GitHub.
	env.store.identities["google|another-google-subject"] = &store.Identity{
		Provider: "google", Subject: "another-google-subject", AccountID: seed.GetUserId(),
		Email: "octocat@example.test", EmailVerified: true,
	}

	_, loginCode := env.completeLogin(t)
	_, data := env.exchange(t, loginCode)
	if data.UserID != seed.GetPublicUserId() {
		t.Fatalf("user_id = %q, want %q", data.UserID, seed.GetPublicUserId())
	}
	if _, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID()); err != nil {
		t.Fatalf("github identity was not bound: %v", err)
	}
}
