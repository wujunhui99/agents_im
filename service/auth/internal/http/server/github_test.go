package server

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github/githubtest"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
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
	fake.RedirectURL = "https://app.example.test/c/auth/github/complete"

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })

	provider, err := github.NewProvider(github.Config{
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
		CompleteURL:  "https://app.example.test/c/auth/github/complete",
		AuthorizeURL: fake.AuthorizeURL(),
		TokenURL:     fake.TokenURL(),
		APIBaseURL:   fake.APIBaseURL(),
	})
	if err != nil {
		t.Fatalf("github.NewProvider: %v", err)
	}
	cfg := config.Config{
		Name: "auth", Host: "127.0.0.1", Port: 8089, DataSource: "postgres://test",
		IssuerURL: "http://127.0.0.1:8089", ResourceURL: "http://127.0.0.1:8090",
		AccessTokenTTL: 3600, RefreshTokenTTL: 86400, AuthCodeTTL: 300,
		TokenAuth:    appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		SessionRedis: appconfig.RedisConfig{Addr: redisServer.Addr()},
		GitHub: config.GitHubOAuthConfig{
			ClientID:     fake.ClientID,
			ClientSecret: fake.ClientSecret,
			RedirectURL:  fake.RedirectURL,
			CompleteURL:  "https://app.example.test/c/auth/github/complete",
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

func (e *githubEnv) start(t *testing.T) socialStartResult {
	t.Helper()
	rec := socialStartRequest(e.handler(), "github", "", "")
	return parseSocialStart(t, rec, githubTransactionCookie)
}

func (e *githubEnv) exchange(t *testing.T, code, state, errCode string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	return socialExchangeRequestForTest(e.handler(), "github", code, state, errCode, cookie, origin)
}

func (e *githubEnv) signIn(t *testing.T) (socialStartResult, *httptest.ResponseRecorder, *authData) {
	t.Helper()
	start := e.start(t)
	rec := e.exchange(t, e.fake.Code, start.state, "", start.cookie, "")
	data := decodeSocialAuthData(t, rec)
	return start, rec, data
}

func TestGitHubStartReturnsJSONAndSetsTransactionCookie(t *testing.T) {
	env := newGitHubEnv(t)
	start := env.start(t)

	if start.authorizationURL.Path != "/login/oauth/authorize" {
		t.Fatalf("authorize location = %s", start.authorizationURL.Redacted())
	}
	query := start.authorizationURL.Query()
	if query.Get("scope") != "read:user user:email" || query.Get("allow_signup") != "true" {
		t.Fatalf("unexpected authorization query: %s", start.authorizationURL.RawQuery)
	}
	if query.Get("client_id") != env.fake.ClientID || query.Get("redirect_uri") != env.fake.RedirectURL {
		t.Fatalf("unexpected client/redirect: %s", start.authorizationURL.RawQuery)
	}
	if !strings.HasSuffix(query.Get("redirect_uri"), "/c/auth/github/complete") {
		t.Fatalf("redirect_uri must target the SPA completion page: %q", query.Get("redirect_uri"))
	}
	cookie := start.cookie
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/c/auth/github" {
		t.Fatalf("transaction cookie = %+v", cookie)
	}
	if cookie.MaxAge <= 0 || cookie.MaxAge > 300 {
		t.Fatalf("transaction cookie MaxAge = %d", cookie.MaxAge)
	}
}

func TestGitHubNewEmailCreatesVerifiedHumanAndIdentity(t *testing.T) {
	env := newGitHubEnv(t)
	start, rec, data := env.signIn(t)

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
	if data.Token == "" || data.Email != "octocat@example.test" || data.AccountType != "user" {
		t.Fatalf("auth payload = %+v", data)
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
	if sessionCookie := sessionCookieFromResponse(rec); sessionCookie == nil || sessionCookie.Value != data.Token || !sessionCookie.Secure {
		t.Fatalf("session cookie = %+v", sessionCookie)
	}

	// Replaying the consumed transaction must fail.
	replay := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed exchange status = %d, want 401 body=%s", replay.Code, replay.Body.String())
	}
	if len(env.users.createCalls) != 1 {
		t.Fatalf("replay created another account: %d", len(env.users.createCalls))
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

	_, _, data := env.signIn(t)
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

	_, _, data := env.signIn(t)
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
	if data.Token == "" {
		t.Fatal("expected a login token")
	}
}

func TestGitHubAgentOnlyEmailCreatesHumanWithoutTouchingAgent(t *testing.T) {
	env := newGitHubEnv(t)
	agent := env.users.addAgent("octocat@example.test")

	_, _, data := env.signIn(t)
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
			rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if _, message := decodeErrorEnvelope(t, rec); message != "email_unverified" {
				t.Fatalf("message = %q, want email_unverified", message)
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
	missingCookie := env.exchange(t, env.fake.Code, start.state, "", nil, "")
	if missingCookie.Code != http.StatusForbidden {
		t.Fatalf("missing cookie status = %d body=%s", missingCookie.Code, missingCookie.Body.String())
	}
	ok := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if ok.Code != http.StatusOK {
		t.Fatalf("valid exchange status = %d body=%s", ok.Code, ok.Body.String())
	}
	// Replaying the same state must fail even with the old cookie attached.
	replay := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed state status = %d, want 401 body=%s", replay.Code, replay.Body.String())
	}
}

func TestGitHubRejectsMismatchedStateCookie(t *testing.T) {
	env := newGitHubEnv(t)
	start := env.start(t)
	wrong := &http.Cookie{Name: githubTransactionCookie, Value: "another-state"}
	rec := env.exchange(t, env.fake.Code, start.state, "", wrong, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	// The real state must still be usable: a cookie mismatch must not consume it.
	ok := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if ok.Code != http.StatusOK {
		t.Fatalf("valid exchange status = %d body=%s", ok.Code, ok.Body.String())
	}
}

func TestGitHubExchangeAccessDenied(t *testing.T) {
	env := newGitHubEnv(t)
	start := env.start(t)
	rec := env.exchange(t, "", start.state, "access_denied", start.cookie, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "access_denied" {
		t.Fatalf("message = %q, want access_denied", message)
	}
	// The state was consumed by the terminal provider error.
	replay := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replay status = %d, want 401", replay.Code)
	}
}

func TestGitHubExistingIdentitySecondLoginDoesNotDuplicate(t *testing.T) {
	env := newGitHubEnv(t)
	_, _, first := env.signIn(t)
	if first.Token == "" {
		t.Fatal("first login failed")
	}
	identityBefore, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}

	_, _, second := env.signIn(t)
	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1 after a second login", len(env.users.createCalls))
	}
	if second.Token == "" {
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
	rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "account_conflict" {
		t.Fatalf("message = %q, want account_conflict", message)
	}
	if len(env.users.createCalls) != 0 {
		t.Fatal("conflicting identity must not create a second human account")
	}
}

func TestGitHubUnconfiguredReturns503AndCallbackRoutesAreGone(t *testing.T) {
	fakeStore := newFakeStore()
	server := New(config.Config{
		Name: "auth", DataSource: "postgres://test", IssuerURL: "https://issuer.example",
		ResourceURL: "https://mcp.example", TokenAuth: appconfig.JWTAuthConfig{AccessSecret: "test-secret"},
	}, fakeStore, token.NewHMACTokenManager("test-secret", time.Hour), log.New(io.Discard, "", 0))
	handler := server.Handler(nil)

	for _, tc := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/c/auth/github/start", http.StatusServiceUnavailable},
		{http.MethodPost, "/c/auth/github/exchange", http.StatusServiceUnavailable},
		{http.MethodGet, "/c/auth/github/callback?code=x&state=y", http.StatusNotFound},
		{http.MethodGet, "/auth/github/callback?code=x&state=y", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, socialRequest(tc.method, tc.path, "", []byte(`{"code":"x"}`)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s status = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
		if tc.want == http.StatusServiceUnavailable && !strings.Contains(rec.Body.String(), "SERVICE_UNAVAILABLE") {
			t.Fatalf("503 body = %s", rec.Body.String())
		}
	}
}

func TestGitHubExchangeRejectsMissingAndUnknownCode(t *testing.T) {
	env := newGitHubEnv(t)
	for _, body := range []string{`{}`, `{"code":"unknown"}`} {
		req := socialRequest(http.MethodPost, "/c/auth/github/exchange", "", []byte(body))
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
	if rec := env.exchange(t, env.fake.Code, first.state, "", first.cookie, ""); rec.Code != http.StatusOK {
		t.Fatalf("first exchange status = %d body=%s", rec.Code, rec.Body.String())
	}

	// A fresh state with the same (already used) authorization code must be
	// rejected by GitHub's token endpoint and surface as github_unavailable.
	second := env.start(t)
	replay := env.exchange(t, env.fake.Code, second.state, "", second.cookie, "")
	if replay.Code != http.StatusServiceUnavailable {
		t.Fatalf("replayed code status = %d body=%s", replay.Code, replay.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, replay); message != "github_unavailable" {
		t.Fatalf("message = %q, want github_unavailable", message)
	}
	if env.fake.Exchanges() != 1 {
		t.Fatalf("successful token exchanges = %d, want 1", env.fake.Exchanges())
	}
}

func TestGitHubTokenEndpointFailureIsUnavailable(t *testing.T) {
	env := newGitHubEnv(t)
	env.fake.TokenStatus = http.StatusInternalServerError

	start := env.start(t)
	rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "github_unavailable" {
		t.Fatalf("message = %q, want github_unavailable", message)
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

	_, _, data := env.signIn(t)
	if data.UserID != seed.GetPublicUserId() {
		t.Fatalf("user_id = %q, want %q", data.UserID, seed.GetPublicUserId())
	}
	if _, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID()); err != nil {
		t.Fatalf("github identity was not bound: %v", err)
	}
}
