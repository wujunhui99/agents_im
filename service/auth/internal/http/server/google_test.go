package server

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google/oidctest"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

type googleEnv struct {
	server   *Server
	store    *fakeStore
	users    *fakeUsers
	sessions *recordingSessions
	fake     *oidctest.Server
	cfg      config.Config
	login    *token.HMACTokenManager
}

func newGoogleEnv(t *testing.T) *googleEnv {
	t.Helper()
	fake, err := oidctest.New()
	if err != nil {
		t.Fatalf("oidctest.New: %v", err)
	}
	t.Cleanup(fake.Close)
	fake.RedirectURL = "https://app.example.test/c/auth/google/complete"

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })

	provider, err := google.NewProvider(google.Config{
		Issuer:       fake.URL,
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	cfg := config.Config{
		Name: "auth", Host: "127.0.0.1", Port: 8089, DataSource: "postgres://test",
		IssuerURL: "http://127.0.0.1:8089", ResourceURL: "http://127.0.0.1:8090",
		AccessTokenTTL: 3600, RefreshTokenTTL: 86400, AuthCodeTTL: 300,
		TokenAuth:    appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		SessionRedis: appconfig.RedisConfig{Addr: redisServer.Addr()},
		Google: config.GoogleOIDCConfig{
			ClientID:     fake.ClientID,
			ClientSecret: fake.ClientSecret,
			RedirectURL:  fake.RedirectURL,
			Issuer:       fake.URL,
			CompleteURL:  "https://app.example.test/c/auth/google/complete",
		},
	}
	loginTokens := token.NewHMACTokenManager("test-secret", time.Hour)
	users := newFakeUsers()
	sessions := newRecordingSessions()
	fakeStore := newFakeStore()
	server := New(cfg, fakeStore, token.NewHMACTokenManager("test-secret", time.Hour), log.New(io.Discard, "", 0),
		WithGoogle(provider, google.NewRedisStateStore(redisClient)),
		WithLoginTokens(loginTokens),
		WithSessions(sessions),
		WithUsers(users, users),
	)
	return &googleEnv{server: server, store: fakeStore, users: users, sessions: sessions, fake: fake, cfg: cfg, login: loginTokens}
}

func (e *googleEnv) handler() http.Handler { return e.server.Handler(nil) }

func (e *googleEnv) start(t *testing.T) socialStartResult {
	t.Helper()
	rec := socialStartRequest(e.handler(), "google", "", "")
	return parseSocialStart(t, rec, googleTransactionCookie)
}

func (e *googleEnv) exchange(t *testing.T, code, state, errCode string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	return socialExchangeRequestForTest(e.handler(), "google", code, state, errCode, cookie, origin)
}

// login runs the complete new SPA exchange flow: start -> provider code ->
// exchange. It returns the start result, exchange response and auth payload.
func (e *googleEnv) signIn(t *testing.T) (socialStartResult, *httptest.ResponseRecorder, *authData) {
	t.Helper()
	start := e.start(t)
	e.fake.Claims.Nonce = start.nonce
	e.fake.CodeChallenge = start.challenge
	rec := e.exchange(t, e.fake.Code, start.state, "", start.cookie, "")
	data := decodeSocialAuthData(t, rec)
	return start, rec, data
}

func TestGoogleStartReturnsJSONAndSetsTransactionCookie(t *testing.T) {
	env := newGoogleEnv(t)
	before := time.Now()
	start := env.start(t)
	after := time.Now()

	query := start.authorizationURL.Query()
	if query.Get("scope") != "openid email profile" {
		t.Fatalf("scope = %q", query.Get("scope"))
	}
	if query.Get("access_type") != "online" || query.Get("prompt") != "select_account" {
		t.Fatalf("unexpected authorization query: %s", start.authorizationURL.RawQuery)
	}
	if query.Get("redirect_uri") != env.fake.RedirectURL {
		t.Fatalf("redirect_uri = %q, want %q", query.Get("redirect_uri"), env.fake.RedirectURL)
	}
	if !strings.HasSuffix(query.Get("redirect_uri"), "/c/auth/google/complete") {
		t.Fatalf("redirect_uri must target the SPA completion page: %q", query.Get("redirect_uri"))
	}
	if start.state == "" || start.nonce == "" || start.challenge == "" {
		t.Fatalf("start missing state/nonce/pkce: %+v", start)
	}

	cookie := start.cookie
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("transaction cookie attributes = %+v", cookie)
	}
	if cookie.Path != "/c/auth/google" {
		t.Fatalf("transaction cookie path = %q", cookie.Path)
	}
	if cookie.MaxAge <= 0 || cookie.MaxAge > 300 {
		t.Fatalf("transaction cookie MaxAge = %d, want ~300s", cookie.MaxAge)
	}
	if cookie.Expires.Before(before.Add(4*time.Minute)) || cookie.Expires.After(after.Add(6*time.Minute)) {
		t.Fatalf("transaction cookie Expires = %v, want ~5min", cookie.Expires)
	}
	if start.expiresAt.Before(before.Add(4*time.Minute)) || start.expiresAt.After(after.Add(6*time.Minute)) {
		t.Fatalf("expires_at = %v, want ~5min", start.expiresAt)
	}
}

func TestGoogleNewEmailCreatesVerifiedHumanAndIdentity(t *testing.T) {
	env := newGoogleEnv(t)
	start, rec, data := env.signIn(t)

	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1", len(env.users.createCalls))
	}
	if got := env.users.createCalls[0]; got.GetEmail() != "alice@example.test" || got.GetAccountType() != "user" || got.GetEmailVerifiedAt() == "" {
		t.Fatalf("CreateUser request = %+v", got)
	}
	identity, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}
	if got := env.store.avatars[identity.AccountID]; got != env.fake.Claims.Picture {
		t.Fatalf("first-login avatar = %q, want google picture %q", got, env.fake.Claims.Picture)
	}
	if identity.AccountID == "" || !identity.EmailVerified || identity.Picture != env.fake.Claims.Picture {
		t.Fatalf("identity = %+v", identity)
	}

	if data.Token == "" || data.Email != "alice@example.test" || data.AccountType != "user" {
		t.Fatalf("auth payload = %+v", data)
	}
	if !strings.HasPrefix(data.UserID, "hum_") {
		t.Fatalf("user_id = %q, want public hum_ id", data.UserID)
	}
	claims, err := env.login.Parse(data.Token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.AuthProvider != "google" || claims.Kind() != "human" {
		t.Fatalf("token claims = %+v", claims)
	}
	if err := env.sessions.Validate(context.Background(), claims.UserID, claims.Device, claims.JTI); err != nil {
		t.Fatalf("session was not recorded: %v", err)
	}
	sessionCookie := sessionCookieFromResponse(rec)
	if sessionCookie == nil || sessionCookie.Value != data.Token || !sessionCookie.HttpOnly || !sessionCookie.Secure {
		t.Fatalf("session cookie = %+v", sessionCookie)
	}
	// The transaction cookie must be cleared after consumption.
	var cleared *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == googleTransactionCookie {
			cleared = cookie
		}
	}
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("transaction cookie was not cleared: %+v", cleared)
	}

	// Replaying the consumed state/login transaction must fail.
	replay := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed exchange status = %d, want 401 body=%s", replay.Code, replay.Body.String())
	}
	if len(env.users.createCalls) != 1 {
		t.Fatalf("replay created another account: %d", len(env.users.createCalls))
	}
}

func TestGoogleExistingVerifiedHumanLinksWithoutCreating(t *testing.T) {
	env := newGoogleEnv(t)
	seed := env.users.addHuman("alice@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "alice@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}

	_, _, data := env.signIn(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0 for an existing human", len(env.users.createCalls))
	}
	if len(env.users.verifyCalls) != 0 {
		t.Fatalf("SetAccountEmailVerified calls = %d, want 0 for an already verified account", len(env.users.verifyCalls))
	}
	identity, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	if data.UserID != seed.GetPublicUserId() {
		t.Fatalf("user_id = %q, want %q", data.UserID, seed.GetPublicUserId())
	}
}

func TestGoogleExistingUnverifiedHumanIsAutoVerified(t *testing.T) {
	env := newGoogleEnv(t)
	seed := env.users.addHuman("alice@example.test", "user", false)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "alice@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: false,
	}

	_, _, data := env.signIn(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0", len(env.users.createCalls))
	}
	if len(env.users.verifyCalls) != 1 || env.users.verifyCalls[0] != "alice@example.test" {
		t.Fatalf("verify calls = %+v, want one auto-verification", env.users.verifyCalls)
	}
	identity, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	if data.Token == "" {
		t.Fatal("expected a login token")
	}
}

func TestGoogleAgentOnlyEmailCreatesHumanWithoutTouchingAgent(t *testing.T) {
	env := newGoogleEnv(t)
	agent := env.users.addAgent("alice@example.test")

	_, _, data := env.signIn(t)
	if len(env.users.createCalls) != 1 {
		t.Fatalf("CreateUser calls = %d, want 1", len(env.users.createCalls))
	}
	if env.users.createCalls[0].GetAccountType() != "user" {
		t.Fatalf("created account_type = %q, want user", env.users.createCalls[0].GetAccountType())
	}
	identity, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}
	if identity.AccountID == agent.GetUserId() {
		t.Fatal("google identity must never bind to the same-email Agent account")
	}
	if data.UserID == agent.GetPublicUserId() {
		t.Fatal("login returned the Agent account")
	}
}

func TestGoogleRejectsAgentReturnedByTypedLookup(t *testing.T) {
	env := newGoogleEnv(t)
	env.users.addAgent("alice@example.test")
	env.users.forceAgent = true

	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge
	rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "account_conflict" {
		t.Fatalf("message = %q, want account_conflict", message)
	}
	if len(env.users.createCalls) != 0 {
		t.Fatal("must not create an account when the lookup resolves to an Agent")
	}
	if _, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("identity must not be bound, err=%v", err)
	}
}

func TestGoogleRejectsUnverifiedEmail(t *testing.T) {
	env := newGoogleEnv(t)
	start := env.start(t)
	fakeFalse := false
	env.fake.Claims.Nonce = start.nonce
	env.fake.Claims.EmailVerified = &fakeFalse
	env.fake.CodeChallenge = start.challenge

	rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "email_unverified" {
		t.Fatalf("message = %q, want email_unverified", message)
	}
	if len(env.users.createCalls) != 0 {
		t.Fatal("unverified Google email must not create an account")
	}
}

func TestGoogleStateIsOneTimeAndCookieBound(t *testing.T) {
	env := newGoogleEnv(t)
	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge

	// Missing browser cookie: reject without consuming the Redis state.
	missingCookie := env.exchange(t, env.fake.Code, start.state, "", nil, "")
	if missingCookie.Code != http.StatusForbidden {
		t.Fatalf("missing cookie status = %d body=%s", missingCookie.Code, missingCookie.Body.String())
	}
	if _, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("identity must not be bound on cookie mismatch, err=%v", err)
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

func TestGoogleRejectsNonceMismatchAndBadPKCE(t *testing.T) {
	t.Run("nonce", func(t *testing.T) {
		env := newGoogleEnv(t)
		start := env.start(t)
		env.fake.Claims.Nonce = "different-nonce"
		env.fake.CodeChallenge = start.challenge
		rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if _, message := decodeErrorEnvelope(t, rec); message != "invalid_token" {
			t.Fatalf("message = %q, want invalid_token", message)
		}
	})
	t.Run("pkce", func(t *testing.T) {
		env := newGoogleEnv(t)
		start := env.start(t)
		env.fake.Claims.Nonce = start.nonce
		env.fake.CodeChallenge = "challenge-that-does-not-match"
		rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if _, message := decodeErrorEnvelope(t, rec); message != "google_unavailable" {
			t.Fatalf("message = %q, want google_unavailable", message)
		}
	})
}

func TestGoogleExistingIdentitySecondLoginDoesNotDuplicate(t *testing.T) {
	env := newGoogleEnv(t)
	_, _, first := env.signIn(t)
	if first.Token == "" {
		t.Fatal("first login failed")
	}
	identityBefore, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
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
	identityAfter, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil || identityAfter.AccountID != identityBefore.AccountID {
		t.Fatalf("identity changed: before=%+v after=%+v err=%v", identityBefore, identityAfter, err)
	}
}

func TestGoogleRejectsAccountAlreadyLinkedToAnotherSubject(t *testing.T) {
	env := newGoogleEnv(t)
	seed := env.users.addHuman("alice@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "alice@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}
	env.store.identities["google|another-google-subject"] = &store.Identity{
		Provider: "google", Subject: "another-google-subject", AccountID: seed.GetUserId(),
		Email: "alice@example.test", EmailVerified: true,
	}

	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge
	rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "account_conflict" {
		t.Fatalf("message = %q, want account_conflict", message)
	}
}

func TestGoogleUnconfiguredReturns503AndCallbackRoutesAreGone(t *testing.T) {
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
		{http.MethodGet, "/c/auth/google/start", http.StatusServiceUnavailable},
		{http.MethodPost, "/c/auth/google/exchange", http.StatusServiceUnavailable},
		{http.MethodGet, "/c/auth/google/callback?code=x&state=y", http.StatusNotFound},
		{http.MethodGet, "/auth/google/callback?code=x&state=y", http.StatusNotFound},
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

func TestGoogleExchangeRejectsMissingAndUnknownCode(t *testing.T) {
	env := newGoogleEnv(t)
	for _, body := range []string{`{}`, `{"code":"unknown"}`} {
		req := socialRequest(http.MethodPost, "/c/auth/google/exchange", "", []byte(body))
		rec := httptest.NewRecorder()
		env.handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
			t.Fatalf("body %s status = %d, want 400/401", body, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("body %s Cache-Control = %q", body, got)
		}
	}
}

func TestGoogleRejectsReplayedAuthorizationCode(t *testing.T) {
	env := newGoogleEnv(t)
	env.fake.EnforceSingleUse = true

	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge
	first := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if first.Code != http.StatusOK {
		t.Fatalf("first exchange status = %d body=%s", first.Code, first.Body.String())
	}

	// A fresh state/nonce with the same (already used) authorization code must be
	// rejected by the token endpoint and surface as google_unavailable.
	second := env.start(t)
	env.fake.Claims.Nonce = second.nonce
	env.fake.CodeChallenge = second.challenge
	replay := env.exchange(t, env.fake.Code, second.state, "", second.cookie, "")
	if replay.Code != http.StatusServiceUnavailable {
		t.Fatalf("replayed code status = %d body=%s", replay.Code, replay.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, replay); message != "google_unavailable" {
		t.Fatalf("message = %q, want google_unavailable", message)
	}
}

func TestGoogleStartRejectsPrefetchAndForeignOrigins(t *testing.T) {
	env := newGoogleEnv(t)
	handler := env.handler()

	prefetch := socialRequest(http.MethodGet, "/c/auth/google/start", "", nil)
	prefetch.Header.Set("Sec-Purpose", "prefetch")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, prefetch)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("prefetch status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("prefetch must not set a transaction cookie: %+v", rec.Result().Cookies())
	}

	for _, origin := range []string{"-", "https://evil.example"} {
		rec := socialStartRequest(handler, "google", "", origin)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("origin %q status = %d body=%s", origin, rec.Code, rec.Body.String())
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("origin %q set a transaction cookie", origin)
		}
	}

	foreignReferer := socialRequest(http.MethodGet, "/c/auth/google/start", "-", nil)
	foreignReferer.Header.Set("Referer", "https://evil.example/login")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, foreignReferer)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign referer status = %d body=%s", rec.Code, rec.Body.String())
	}

	validReferer := socialRequest(http.MethodGet, "/c/auth/google/start", "-", nil)
	validReferer.Header.Set("Referer", "https://agtim.io/login")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, validReferer)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid referer status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGoogleExchangeRejectsForeignOriginWithoutConsumingState(t *testing.T) {
	env := newGoogleEnv(t)
	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge

	foreign := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "https://evil.example")
	if foreign.Code != http.StatusForbidden {
		t.Fatalf("foreign origin status = %d body=%s", foreign.Code, foreign.Body.String())
	}
	if got := foreign.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	missing := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "-")
	if missing.Code != http.StatusForbidden {
		t.Fatalf("missing origin status = %d body=%s", missing.Code, missing.Body.String())
	}
	// The legitimate request must still succeed: rejected origins do not consume state.
	ok := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if ok.Code != http.StatusOK {
		t.Fatalf("valid exchange after rejected origins status = %d body=%s", ok.Code, ok.Body.String())
	}
}

func TestGoogleExchangeProviderErrorConsumesState(t *testing.T) {
	env := newGoogleEnv(t)
	start := env.start(t)
	rec := env.exchange(t, "", start.state, "access_denied", start.cookie, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, message := decodeErrorEnvelope(t, rec); message != "access_denied" {
		t.Fatalf("message = %q, want access_denied", message)
	}
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge
	replay := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replay after provider error status = %d, want 401 body=%s", replay.Code, replay.Body.String())
	}
}

// failingStateStore fails every operation so the start handler can be tested
// without a live Redis.
type failingStateStore struct{ err error }

func (f failingStateStore) PutState(context.Context, string, google.LoginState, time.Duration) error {
	return f.err
}

func (f failingStateStore) ConsumeState(context.Context, string) (google.LoginState, bool, error) {
	return google.LoginState{}, false, f.err
}

func (f failingStateStore) PutLoginCode(context.Context, string, []byte, time.Duration) error {
	return f.err
}

func (f failingStateStore) ConsumeLoginCode(context.Context, string) ([]byte, bool, error) {
	return nil, false, f.err
}

// A Redis failure must be reported as a state-store problem, not the catch-all
// "temporarily unavailable", and the log must keep the underlying error for the
// trace_id in the response.
func TestGoogleStartStateStoreFailureIsDiagnosable(t *testing.T) {
	env := newGoogleEnv(t)
	var logs bytes.Buffer
	env.server.logger = log.New(&logs, "", 0)
	env.server.googleStates = failingStateStore{err: errors.New("dial tcp 10.43.0.10:53: no such host")}

	rec := socialStartRequest(env.handler(), "google", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	code, message := decodeErrorEnvelope(t, rec)
	if code != "SERVICE_UNAVAILABLE" {
		t.Fatalf("code = %q", code)
	}
	if message != "google login state store is unavailable" {
		t.Fatalf("message = %q", message)
	}
	if !strings.Contains(logs.String(), "reason=state_store") {
		t.Fatalf("log does not explain the reason: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "no such host") {
		t.Fatalf("log lost the underlying error: %q", logs.String())
	}
}

// A failed OIDC discovery (the actual 2026-12 outage: a dead fetch-proxy host)
// must be reported as a provider problem and logged with its discovery reason.
func TestGoogleStartProviderDiscoveryFailureIsDiagnosable(t *testing.T) {
	env := newGoogleEnv(t)
	var logs bytes.Buffer
	env.server.logger = log.New(&logs, "", 0)

	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(issuer.Close)

	provider, err := google.NewProvider(google.Config{
		Issuer:       issuer.URL,
		ClientID:     env.cfg.Google.ClientID,
		ClientSecret: env.cfg.Google.ClientSecret,
		RedirectURL:  env.cfg.Google.RedirectURL,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	env.server.google = provider

	rec := socialStartRequest(env.handler(), "google", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	_, message := decodeErrorEnvelope(t, rec)
	if message != "google login provider is unavailable" {
		t.Fatalf("message = %q", message)
	}
	if !strings.Contains(logs.String(), "reason=oidc_discovery") {
		t.Fatalf("log does not explain the reason: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "status 503") {
		t.Fatalf("log lost the upstream status: %q", logs.String())
	}
	if strings.Contains(logs.String(), env.cfg.Google.ClientSecret) {
		t.Fatal("log leaked the Google client secret")
	}
}
