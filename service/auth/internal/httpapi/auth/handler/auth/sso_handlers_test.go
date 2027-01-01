package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
	"google.golang.org/grpc"
)

type fakeSessionManager struct {
	claims      token.Claims
	authErr     error
	validateErr error
	logoutErr   error
	logoutCalls int
	logoutToken string
}

func (f *fakeSessionManager) Authenticate(context.Context, string) (token.Claims, error) {
	if f.authErr != nil {
		return token.Claims{}, f.authErr
	}
	return f.claims, nil
}

func (f *fakeSessionManager) ValidateToken(string) (token.Claims, error) {
	if f.validateErr != nil {
		return token.Claims{}, f.validateErr
	}
	return f.claims, nil
}

func (f *fakeSessionManager) Logout(_ context.Context, rawToken string) error {
	f.logoutCalls++
	f.logoutToken = rawToken
	return f.logoutErr
}

type fakeProfileLoader struct {
	user *userclient.UserEntity
	err  error
}

func (f *fakeProfileLoader) GetUserByID(context.Context, *userclient.GetUserByIDRequest, ...grpc.CallOption) (*userclient.UserResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &userclient.UserResponse{User: f.user}, nil
}

func sessionSvcCtx(manager *fakeSessionManager, profiles *fakeProfileLoader) *svc.ServiceContext {
	return &svc.ServiceContext{SessionManager: manager, UserProfiles: profiles}
}

func TestSessionHandlerReturnsSharedCookieSession(t *testing.T) {
	manager := &fakeSessionManager{claims: token.Claims{
		UserID:       "1001",
		PublicUserID: "hum_PUBLIC00000000000000A",
		AccountType:  "human",
		ExpiresAt:    time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	profiles := &fakeProfileLoader{user: &userclient.UserEntity{
		UserId:              "1001",
		PublicUserId:        "hum_PUBLIC00000000000000A",
		Email:               "owner@example.com",
		DisplayName:         "Owner",
		Name:                "Owner Name",
		AccountType:         "user",
		PublicAvatarMediaId: "med_avatar",
		AvatarUrl:           "/media/avatars/med_avatar",
	}}
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "shared-token"})
	rec := httptest.NewRecorder()
	SessionHandler(sessionSvcCtx(manager, profiles)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
		Data struct {
			UserID        string `json:"user_id"`
			Email         string `json:"email"`
			DisplayName   string `json:"display_name"`
			AccountType   string `json:"account_type"`
			AvatarMediaID string `json:"avatar_media_id"`
			Token         string `json:"token"`
			ExpiresAt     string `json:"expires_at"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Code != "OK" || body.Data.Token != "shared-token" || body.Data.UserID != "hum_PUBLIC00000000000000A" || body.Data.Email != "owner@example.com" || body.Data.DisplayName != "Owner" || body.Data.AvatarMediaID != "med_avatar" || body.Data.ExpiresAt != "2099-01-01T00:00:00Z" {
		t.Fatalf("unexpected session payload: %+v", body)
	}
}

func TestSessionHandlerRejectsMissingOrInvalidCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	profiles := &fakeProfileLoader{}

	rec := httptest.NewRecorder()
	SessionHandler(sessionSvcCtx(&fakeSessionManager{}, profiles)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/session", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing cookie status = %d", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("missing cookie should not write clear cookies")
	}

	manager := &fakeSessionManager{authErr: apperror.Unauthenticated("token session is not active")}
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "stale-token"})
	rec = httptest.NewRecorder()
	SessionHandler(sessionSvcCtx(manager, profiles)).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid cookie status = %d", rec.Code)
	}
	var clearedShared bool
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == gatewayauth.HumanSessionCookieName && cookie.Domain == "agtim.io" && cookie.MaxAge < 0 {
			clearedShared = true
		}
	}
	if !clearedShared {
		t.Fatal("invalid shared cookie was not cleared")
	}
}

func TestSessionHandlerRejectsAgentSession(t *testing.T) {
	manager := &fakeSessionManager{claims: token.Claims{UserID: "agt_1", AccountType: "agent"}}
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "agent-token"})
	rec := httptest.NewRecorder()
	SessionHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent session status = %d, want 401", rec.Code)
	}
}

func TestSessionHandlerDoesNotClearCookiesOnTransientErrors(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	cases := []struct {
		name       string
		manager    *fakeSessionManager
		profiles   *fakeProfileLoader
		wantStatus int
	}{
		{
			name:       "service unavailable from session manager",
			manager:    &fakeSessionManager{authErr: apperror.ServiceUnavailable("shared session is not configured")},
			profiles:   &fakeProfileLoader{},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "internal error from session manager",
			manager:    &fakeSessionManager{authErr: apperror.Internal("read active session failed")},
			profiles:   &fakeProfileLoader{},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "internal profile lookup error",
			manager:    &fakeSessionManager{claims: token.Claims{UserID: "1001", AccountType: "human", ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}},
			profiles:   &fakeProfileLoader{err: apperror.Internal("user rpc failed")},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "service unavailable profile lookup error",
			manager:    &fakeSessionManager{claims: token.Claims{UserID: "1001", AccountType: "human", ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}},
			profiles:   &fakeProfileLoader{err: apperror.ServiceUnavailable("identity unavailable")},
			wantStatus: http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
			req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "shared-token"})
			rec := httptest.NewRecorder()
			SessionHandler(sessionSvcCtx(tc.manager, tc.profiles)).ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if cookies := rec.Result().Cookies(); len(cookies) != 0 {
				t.Fatalf("transient failure wrote cookies: %+v", cookies)
			}
		})
	}
}

func TestLogoutHandlerRevokesAndClearsCookies(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	manager := &fakeSessionManager{}
	req := httptest.NewRequest(http.MethodPost, "https://mail.agtim.io/auth/logout", nil)
	req.Host = "mail.agtim.io"
	req.Header.Set("Origin", "https://mail.agtim.io")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "shared-token"})
	rec := httptest.NewRecorder()
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if manager.logoutCalls != 1 || manager.logoutToken != "shared-token" {
		t.Fatalf("logout calls=%d token=%q", manager.logoutCalls, manager.logoutToken)
	}
	if !containsClearedCookie(rec.Result().Cookies(), gatewayauth.HumanSessionCookieName, "agtim.io") {
		t.Fatal("shared session cookie was not cleared")
	}
	if !containsClearedCookie(rec.Result().Cookies(), gatewayauth.HumanSessionHintCookieName, "agtim.io") {
		t.Fatal("shared hint cookie was not cleared")
	}
}

func TestLogoutHandlerClearsCookiesForWebSlotBearerToken(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	manager := &fakeSessionManager{claims: token.Claims{UserID: "1001", Device: "web"}}
	req := httptest.NewRequest(http.MethodPost, "https://agtim.io/auth/logout", nil)
	req.Host = "agtim.io"
	req.Header.Set("Authorization", "Bearer web-token")
	rec := httptest.NewRecorder()
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if manager.logoutCalls != 1 || manager.logoutToken != "web-token" {
		t.Fatalf("logout calls=%d token=%q", manager.logoutCalls, manager.logoutToken)
	}
	if !containsClearedCookie(rec.Result().Cookies(), gatewayauth.HumanSessionCookieName, "agtim.io") || !containsClearedCookie(rec.Result().Cookies(), gatewayauth.HumanSessionHintCookieName, "agtim.io") {
		t.Fatal("web-slot logout did not clear shared cookies")
	}
}

func TestLogoutHandlerConsoleSlotDoesNotClearSharedCookies(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	manager := &fakeSessionManager{claims: token.Claims{UserID: "1001", Device: "console"}}
	req := httptest.NewRequest(http.MethodPost, "https://console.agtim.io/auth/logout", nil)
	req.Host = "console.agtim.io"
	req.Header.Set("Authorization", "Bearer console-token")
	// The browser also sends the unrelated shared browser cookie; console logout
	// must not clear it.
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "shared-token"})
	rec := httptest.NewRecorder()
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if manager.logoutCalls != 1 || manager.logoutToken != "console-token" {
		t.Fatalf("logout calls=%d token=%q", manager.logoutCalls, manager.logoutToken)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("console logout cleared shared cookies: %+v", cookies)
	}
}

func TestLogoutHandlerInvalidBearerDoesNotClearSharedCookies(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	manager := &fakeSessionManager{validateErr: apperror.Unauthenticated("token expired")}
	req := httptest.NewRequest(http.MethodPost, "https://console.agtim.io/auth/logout", nil)
	req.Host = "console.agtim.io"
	req.Header.Set("Authorization", "Bearer stale-console-token")
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "shared-token"})
	rec := httptest.NewRecorder()
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("stale bearer logout cleared shared cookies: %+v", cookies)
	}
}

func TestLogoutHandlerRejectsCrossOriginAndAllowsMissingToken(t *testing.T) {
	manager := &fakeSessionManager{}
	req := httptest.NewRequest(http.MethodPost, "https://mail.agtim.io/auth/logout", nil)
	req.Host = "mail.agtim.io"
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout status = %d, want 403", rec.Code)
	}
	if manager.logoutCalls != 0 {
		t.Fatal("cross-origin logout reached the session manager")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://agtim.io/auth/logout", nil)
	req.Host = "agtim.io"
	LogoutHandler(sessionSvcCtx(manager, &fakeProfileLoader{})).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || manager.logoutCalls != 0 {
		t.Fatalf("missing-token logout status=%d calls=%d", rec.Code, manager.logoutCalls)
	}
}

func containsClearedCookie(cookies []*http.Cookie, name, domain string) bool {
	for _, cookie := range cookies {
		if cookie.Name == name && cookie.Domain == domain && cookie.MaxAge < 0 {
			return true
		}
	}
	return false
}

func TestSessionHandlerSyncsSharedCookieFromBearerSession(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	manager := &fakeSessionManager{claims: token.Claims{
		UserID:       "1001",
		PublicUserID: "hum_PUBLIC00000000000000A",
		AccountType:  "human",
		ExpiresAt:    time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	profiles := &fakeProfileLoader{user: &userclient.UserEntity{
		UserId:       "1001",
		PublicUserId: "hum_PUBLIC00000000000000A",
		Email:        "owner@example.com",
		DisplayName:  "Owner",
		AccountType:  "user",
	}}
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.Header.Set("Authorization", "Bearer local-session-token")
	// A stale cookie must not prevent a valid explicit bearer session from
	// repairing the shared cookies.
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: "stale-token"})
	rec := httptest.NewRecorder()
	SessionHandler(sessionSvcCtx(manager, profiles)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var sessionCookie, hintCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		switch cookie.Name {
		case gatewayauth.HumanSessionCookieName:
			sessionCookie = cookie
		case gatewayauth.HumanSessionHintCookieName:
			hintCookie = cookie
		}
	}
	if sessionCookie == nil || sessionCookie.Value != "local-session-token" || !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.Domain != "agtim.io" || sessionCookie.MaxAge <= 0 {
		t.Fatalf("session cookie = %+v", sessionCookie)
	}
	if hintCookie == nil || hintCookie.Value != "1" || hintCookie.Domain != "agtim.io" {
		t.Fatalf("hint cookie = %+v", hintCookie)
	}
}
