package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// fakeSessionStore keeps independent sessions per jti, like the Redis store.
type fakeSessionStore struct {
	active map[string]middleware.Session
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{active: map[string]middleware.Session{}}
}

func (s *fakeSessionStore) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.active[session.UserID+"\x00"+session.JTI] = session
	return nil
}

func (s *fakeSessionStore) Validate(_ context.Context, userID, device, jti string) error {
	if _, ok := s.active[userID+"\x00"+jti]; !ok {
		return apperror.Unauthenticated("token session is not active")
	}
	return nil
}

func (s *fakeSessionStore) List(_ context.Context, userID string) ([]middleware.Session, error) {
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *fakeSessionStore) Revoke(_ context.Context, userID, jti string) error {
	key := userID + "\x00" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *fakeSessionStore) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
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

func testAuthConfig() config.JWTAuthConfig {
	return config.JWTAuthConfig{AccessSecret: "shared-gateway-secret", AccessExpire: 3600}
}

func issueToken(t *testing.T, userID, device string) (string, token.Claims) {
	t.Helper()
	cfg := testAuthConfig()
	manager := token.NewHMACTokenManager(cfg.AccessSecret, time.Duration(cfg.AccessExpire)*time.Second)
	raw, claims, err := manager.Issue(userID, userID, device, "")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return raw, claims
}

func TestAuthenticateRejectsStaleSession(t *testing.T) {
	store := newFakeSessionStore()
	authenticator := New(testAuthConfig(), store)

	_, activeClaims := issueToken(t, "usr_auth_1", "web")
	staleToken := func() string {
		raw, _ := issueToken(t, "usr_auth_1", "web")
		return raw
	}()
	if err := store.Create(context.Background(), middleware.Session{
		UserID: activeClaims.UserID, JTI: activeClaims.JTI, Device: activeClaims.Device,
	}, time.Hour, 0); err != nil {
		t.Fatalf("set active session: %v", err)
	}

	if _, err := authenticator.Authenticate(context.Background(), staleToken); err == nil {
		t.Fatal("stale jti token was accepted")
	}
	if _, err := authenticator.Authenticate(context.Background(), ""); err == nil {
		t.Fatal("missing token was accepted")
	}
}

func TestAuthenticateRequestReadsQueryTokenOnlyWhenAllowed(t *testing.T) {
	store := newFakeSessionStore()
	authenticator := New(testAuthConfig(), store)
	raw, claims := issueToken(t, "usr_auth_2", "web")
	if err := store.Create(context.Background(), middleware.Session{
		UserID: claims.UserID, JTI: claims.JTI, Device: claims.Device,
	}, time.Hour, 0); err != nil {
		t.Fatalf("set active session: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/ws?token="+raw, nil)
	if _, err := authenticator.AuthenticateRequest(request, false); err == nil {
		t.Fatal("query token accepted while disabled")
	}
	got, err := authenticator.AuthenticateRequest(request, true)
	if err != nil {
		t.Fatalf("query token rejected while allowed: %v", err)
	}
	if got.UserID != "usr_auth_2" {
		t.Fatalf("user id = %q", got.UserID)
	}
}

func TestHTTPMiddlewareInjectsClaimsAndRejectsStaleSession(t *testing.T) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	store := newFakeSessionStore()
	authenticator := New(testAuthConfig(), store)
	raw, claims := issueToken(t, "usr_auth_3", "ios")
	if err := store.Create(context.Background(), middleware.Session{
		UserID: claims.UserID, JTI: claims.JTI, Device: claims.Device,
	}, time.Hour, 0); err != nil {
		t.Fatalf("set active session: %v", err)
	}
	handler := authenticator.HTTPMiddleware()(func(w http.ResponseWriter, r *http.Request) {
		if got, _ := r.Context().Value(UserIDClaim).(string); got != "usr_auth_3" {
			t.Fatalf("%s = %q", UserIDClaim, got)
		}
		if got, _ := r.Context().Value(SessionIDClaim).(string); got != claims.JTI {
			t.Fatalf("%s = %q, want %q", SessionIDClaim, got, claims.JTI)
		}
		if got, _ := r.Context().Value(DeviceClaim).(string); got != "ios" {
			t.Fatalf("%s = %q", DeviceClaim, got)
		}
		w.WriteHeader(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/me", nil)
	request.Header.Set("Authorization", "Bearer "+raw)
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("authenticated status = %d, want %d", recorder.Code, http.StatusNoContent)
	}

	// A token whose jti is no longer the active session must be rejected with 401.
	staleRaw, _ := issueToken(t, "usr_auth_3", "ios")
	request = httptest.NewRequest(http.MethodGet, "/me", nil)
	request.Header.Set("Authorization", "Bearer "+staleRaw)
	recorder = httptest.NewRecorder()
	handler(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("stale session status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestWithClaimsExposesPublicUserIDWithInternalFallback(t *testing.T) {
	cfg := testAuthConfig()
	manager := token.NewHMACTokenManager(cfg.AccessSecret, time.Duration(cfg.AccessExpire)*time.Second)
	_, claims, err := manager.IssueWithPublicID("121951902360403968", "hum_AAAAAAAAAAAAAAAAAAAAAA", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	ctx := WithClaims(context.Background(), claims)
	if got, _ := ctxuser.UserID(ctx); got != "121951902360403968" {
		t.Fatalf("internal user id = %q", got)
	}
	if got, _ := ctxuser.PublicUserID(ctx); got != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("public user id = %q", got)
	}

	legacy, legacyClaims, err := manager.Issue("121951902360403968", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("legacy issue: %v", err)
	}
	_ = legacy
	legacyCtx := WithClaims(context.Background(), legacyClaims)
	if got, _ := ctxuser.PublicUserID(legacyCtx); got != "121951902360403968" {
		t.Fatalf("legacy public fallback = %q", got)
	}
}
