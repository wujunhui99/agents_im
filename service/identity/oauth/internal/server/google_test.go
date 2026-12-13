package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google/oidctest"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

// fakeUsers implements the two user-rpc surfaces the Google flow needs:
// userclient.User (CreateUser/GetUserByID) and AccountDirectory (typed human
// lookup + SetAccountEmailVerified). Other methods are promoted from the nil
// embedded interface and must not be called by this flow.
type fakeUsers struct {
	userclient.User
	userclient.AccountDirectory

	mu            sync.Mutex
	humans        map[string]*userclient.UserEntity
	agents        map[string]*userclient.UserEntity
	byID          map[string]*userclient.UserEntity
	nextID        int
	createCalls   []*userclient.CreateUserRequest
	verifyCalls   []string
	forceAgent    bool
	createErr     error
	getByIDErr    error
	accountGetErr error
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{
		humans: map[string]*userclient.UserEntity{},
		agents: map[string]*userclient.UserEntity{},
		byID:   map[string]*userclient.UserEntity{},
		nextID: 2000,
	}
}

func (f *fakeUsers) addHuman(email, accountType string, verified bool) *userclient.UserEntity {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	user := &userclient.UserEntity{
		UserId:       fmt.Sprintf("%d", f.nextID),
		PublicUserId: "hum_TESTPUBLICID000000000",
		Email:        email,
		DisplayName:  "Seeded User",
		Name:         "Seeded User",
		AccountType:  accountType,
	}
	f.humans[email] = user
	f.byID[user.GetUserId()] = user
	return user
}

func (f *fakeUsers) addAgent(email string) *userclient.UserEntity {
	f.mu.Lock()
	defer f.mu.Unlock()
	user := &userclient.UserEntity{
		UserId:       "agent-1001",
		PublicUserId: "agt_TESTPUBLICID000000000",
		Email:        email,
		DisplayName:  "Agent",
		AccountType:  "agent",
	}
	f.agents[email] = user
	f.byID[user.GetUserId()] = user
	return user
}

func (f *fakeUsers) CreateUser(_ context.Context, in *userclient.CreateUserRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls = append(f.createCalls, in)
	if f.createErr != nil {
		return nil, f.createErr
	}
	if _, exists := f.humans[in.GetEmail()]; exists {
		return nil, status.Error(codes.AlreadyExists, "human account exists")
	}
	f.nextID++
	user := &userclient.UserEntity{
		UserId:       fmt.Sprintf("%d", f.nextID),
		PublicUserId: "hum_NEWPUBLICID00000000000",
		Email:        in.GetEmail(),
		DisplayName:  in.GetDisplayName(),
		Name:         in.GetName(),
		AccountType:  in.GetAccountType(),
	}
	f.humans[in.GetEmail()] = user
	f.byID[user.GetUserId()] = user
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) GetUserByID(_ context.Context, in *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getByIDErr != nil {
		return nil, f.getByIDErr
	}
	user, ok := f.byID[in.GetUserId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) GetAccountByEmail(_ context.Context, in *userclient.GetAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.accountGetErr != nil {
		return nil, f.accountGetErr
	}
	if f.forceAgent {
		if agent, ok := f.agents[in.GetEmail()]; ok {
			return &userclient.UserResponse{User: agent}, nil
		}
	}
	user, ok := f.humans[in.GetEmail()]
	if !ok || in.GetAccountType() != "human" {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) ExistsAccountByEmail(_ context.Context, in *userclient.ExistsAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.ExistsAccountByEmailResponse, error) {
	_, human := f.humans[in.GetEmail()]
	_, agent := f.agents[in.GetEmail()]
	exists := human
	if in.GetAccountType() == "agent" {
		exists = agent
	}
	return &userclient.ExistsAccountByEmailResponse{Email: in.GetEmail(), Exists: exists, AccountType: in.GetAccountType()}, nil
}

func (f *fakeUsers) SetAccountEmailVerified(_ context.Context, in *userclient.SetAccountEmailVerifiedRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyCalls = append(f.verifyCalls, in.GetEmail())
	user, ok := f.humans[in.GetEmail()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

type recordingSessions struct {
	mu      sync.Mutex
	active  map[string]middleware.Session
	records []middleware.Session
}

func newRecordingSessions() *recordingSessions {
	return &recordingSessions{active: map[string]middleware.Session{}}
}

func (s *recordingSessions) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[session.UserID+"|"+session.JTI] = session
	s.records = append(s.records, session)
	return nil
}

func (s *recordingSessions) Validate(_ context.Context, userID, device, jti string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.active[userID+"|"+jti]; !ok {
		return errors.New("session is not active")
	}
	return nil
}

func (s *recordingSessions) List(_ context.Context, userID string) ([]middleware.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *recordingSessions) Revoke(_ context.Context, userID, jti string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + "|" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *recordingSessions) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	revoked := 0
	for key, session := range s.active {
		if session.UserID != userID || session.JTI == keepJTI {
			continue
		}
		delete(s.active, key)
		revoked++
	}
	return revoked, nil
}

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
	fake.RedirectURL = "https://app.example.test/auth/google/callback"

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
		Name: "oauth", Host: "127.0.0.1", Port: 8089, DataSource: "postgres://test",
		IssuerURL: "http://127.0.0.1:8089", ResourceURL: "http://127.0.0.1:8090",
		AccessTokenTTL: 3600, RefreshTokenTTL: 86400, AuthCodeTTL: 300,
		TokenAuth:    appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		SessionRedis: appconfig.RedisConfig{Addr: redisServer.Addr()},
		Google: config.GoogleOIDCConfig{
			ClientID:     fake.ClientID,
			ClientSecret: fake.ClientSecret,
			RedirectURL:  fake.RedirectURL,
			Issuer:       fake.URL,
			CompleteURL:  "https://app.example.test/auth/google/complete",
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

type startResult struct {
	state     string
	nonce     string
	challenge string
	cookie    *http.Cookie
	location  *url.URL
}

func (e *googleEnv) start(t *testing.T) startResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/auth/google/start", nil)
	rec := httptest.NewRecorder()
	e.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse start location: %v", err)
	}
	query := location.Query()
	var cookie *http.Cookie
	for _, candidate := range rec.Result().Cookies() {
		if candidate.Name == googleStateCookie {
			cookie = candidate
		}
	}
	if cookie == nil {
		t.Fatal("start did not set the state cookie")
	}
	return startResult{
		state:     query.Get("state"),
		nonce:     query.Get("nonce"),
		challenge: query.Get("code_challenge"),
		cookie:    cookie,
		location:  location,
	}
}

func (e *googleEnv) callback(t *testing.T, state, code string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	query := url.Values{"state": {state}, "code": {code}}
	req := httptest.NewRequest(http.MethodGet, "/auth/google/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.handler().ServeHTTP(rec, req)
	return rec
}

func callbackOutcome(t *testing.T, rec *httptest.ResponseRecorder) (code, errCode string) {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("callback status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse callback location: %v", err)
	}
	return location.Query().Get("code"), location.Query().Get("error")
}

func (e *googleEnv) completeLogin(t *testing.T) (startResult, string) {
	t.Helper()
	start := e.start(t)
	e.fake.Claims.Nonce = start.nonce
	e.fake.CodeChallenge = start.challenge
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

func (e *googleEnv) exchange(t *testing.T, code string) (*httptest.ResponseRecorder, *authData) {
	t.Helper()
	body := strings.NewReader(fmt.Sprintf(`{"code":%q}`, code))
	req := httptest.NewRequest(http.MethodPost, "/auth/google/exchange", body)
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

func TestGoogleNewEmailCreatesVerifiedHumanAndIdentity(t *testing.T) {
	env := newGoogleEnv(t)
	start, loginCode := env.completeLogin(t)

	if start.location.Query().Get("scope") != "openid email profile" {
		t.Fatalf("scope = %q", start.location.Query().Get("scope"))
	}
	if start.location.Query().Get("access_type") != "online" || start.location.Query().Get("prompt") != "select_account" {
		t.Fatalf("unexpected authorization query: %s", start.location.RawQuery)
	}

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

	rec, data := env.exchange(t, loginCode)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", rec.Code, rec.Body.String())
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

	// Replaying the one-time login code must fail.
	replay, _ := env.exchange(t, loginCode)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed exchange status = %d, want 401", replay.Code)
	}
}

func TestGoogleExistingVerifiedHumanLinksWithoutCreating(t *testing.T) {
	env := newGoogleEnv(t)
	seed := env.users.addHuman("alice@example.test", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "alice@example.test",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}

	_, loginCode := env.completeLogin(t)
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
	_, data := env.exchange(t, loginCode)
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

	_, loginCode := env.completeLogin(t)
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
	_, data := env.exchange(t, loginCode)
	if data.Token == "" {
		t.Fatal("expected a login token")
	}
}

func TestGoogleAgentOnlyEmailCreatesHumanWithoutTouchingAgent(t *testing.T) {
	env := newGoogleEnv(t)
	agent := env.users.addAgent("alice@example.test")

	_, loginCode := env.completeLogin(t)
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
	_, data := env.exchange(t, loginCode)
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
	rec := env.callback(t, start.state, env.fake.Code, start.cookie)
	_, errCode := callbackOutcome(t, rec)
	if errCode != "account_conflict" {
		t.Fatalf("error = %q, want account_conflict", errCode)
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

	rec := env.callback(t, start.state, env.fake.Code, start.cookie)
	_, errCode := callbackOutcome(t, rec)
	if errCode != "email_unverified" {
		t.Fatalf("error = %q, want email_unverified", errCode)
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

func TestGoogleRejectsNonceMismatchAndBadPKCE(t *testing.T) {
	t.Run("nonce", func(t *testing.T) {
		env := newGoogleEnv(t)
		start := env.start(t)
		env.fake.Claims.Nonce = "different-nonce"
		env.fake.CodeChallenge = start.challenge
		rec := env.callback(t, start.state, env.fake.Code, start.cookie)
		if _, errCode := callbackOutcome(t, rec); errCode != "invalid_token" {
			t.Fatalf("error = %q, want invalid_token", errCode)
		}
	})
	t.Run("pkce", func(t *testing.T) {
		env := newGoogleEnv(t)
		start := env.start(t)
		env.fake.Claims.Nonce = start.nonce
		env.fake.CodeChallenge = "challenge-that-does-not-match"
		rec := env.callback(t, start.state, env.fake.Code, start.cookie)
		if _, errCode := callbackOutcome(t, rec); errCode != "google_unavailable" {
			t.Fatalf("error = %q, want google_unavailable", errCode)
		}
	})
}

func TestGoogleExistingIdentitySecondLoginDoesNotDuplicate(t *testing.T) {
	env := newGoogleEnv(t)
	_, firstCode := env.completeLogin(t)
	if _, data := env.exchange(t, firstCode); data.Token == "" {
		t.Fatal("first login failed")
	}
	identityBefore, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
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
	rec := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, rec); errCode != "account_conflict" {
		t.Fatalf("error = %q, want account_conflict", errCode)
	}
}

func TestGoogleUnconfiguredReturns503(t *testing.T) {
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
		{http.MethodGet, "/auth/google/start"},
		{http.MethodGet, "/auth/google/callback?code=x&state=y"},
		{http.MethodPost, "/auth/google/exchange"},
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

func TestGoogleExchangeRejectsMissingAndUnknownCode(t *testing.T) {
	env := newGoogleEnv(t)
	for _, body := range []string{`{}`, `{"code":"unknown"}`} {
		req := httptest.NewRequest(http.MethodPost, "/auth/google/exchange", strings.NewReader(body))
		rec := httptest.NewRecorder()
		env.handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
			t.Fatalf("body %s status = %d, want 400/401", body, rec.Code)
		}
	}
}

func TestGoogleRejectsReplayedAuthorizationCode(t *testing.T) {
	env := newGoogleEnv(t)
	env.fake.EnforceSingleUse = true

	start := env.start(t)
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge
	first := env.callback(t, start.state, env.fake.Code, start.cookie)
	if _, errCode := callbackOutcome(t, first); errCode != "" {
		t.Fatalf("first callback error = %q", errCode)
	}

	// A fresh state/nonce with the same (already used) authorization code must be
	// rejected by the token endpoint and surface as google_unavailable.
	second := env.start(t)
	env.fake.Claims.Nonce = second.nonce
	env.fake.CodeChallenge = second.challenge
	replay := env.callback(t, second.state, env.fake.Code, second.cookie)
	if _, errCode := callbackOutcome(t, replay); errCode != "google_unavailable" {
		t.Fatalf("replayed code error = %q, want google_unavailable", errCode)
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

func decodeErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v body=%s", err, rec.Body.String())
	}
	return envelope.Code, envelope.Message
}

// A Redis failure must be reported as a state-store problem, not the catch-all
// "temporarily unavailable", and the log must keep the underlying error for the
// trace_id in the response.
func TestGoogleStartStateStoreFailureIsDiagnosable(t *testing.T) {
	env := newGoogleEnv(t)
	var logs bytes.Buffer
	env.server.logger = log.New(&logs, "", 0)
	env.server.googleStates = failingStateStore{err: errors.New("dial tcp 10.43.0.10:53: no such host")}

	rec := httptest.NewRecorder()
	env.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/google/start", nil))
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

	rec := httptest.NewRecorder()
	env.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/google/start", nil))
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
