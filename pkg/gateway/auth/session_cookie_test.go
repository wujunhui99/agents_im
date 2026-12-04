package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSetSessionTokenWritesHostOnlyHttpOnlyCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	expiresAt := time.Now().Add(time.Hour)
	SetSessionToken(rec, "jwt-token", expiresAt)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != HumanSessionCookieName || cookie.Value != "jwt-token" {
		t.Fatalf("cookie = %+v", cookie)
	}
	if !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("cookie must be HttpOnly+Secure: %+v", cookie)
	}
	if cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("cookie SameSite/Path = %v/%q", cookie.SameSite, cookie.Path)
	}
	if cookie.Domain != "" {
		t.Fatalf("cookie must be host-only, got Domain=%q", cookie.Domain)
	}
	if cookie.MaxAge <= 0 || cookie.Expires.IsZero() {
		t.Fatalf("cookie expiry missing: %+v", cookie)
	}
}

func TestSetSessionTokenIgnoresEmptyToken(t *testing.T) {
	rec := httptest.NewRecorder()
	SetSessionToken(rec, "", time.Now().Add(time.Hour))
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("empty token must not set a cookie: %+v", cookies)
	}
}

func TestSessionTokenFromRequest(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize", nil)
	if got := SessionTokenFromRequest(req); got != "" {
		t.Fatalf("missing cookie = %q", got)
	}
	req.AddCookie(&http.Cookie{Name: HumanSessionCookieName, Value: "  jwt-token  "})
	if got := SessionTokenFromRequest(req); got != "jwt-token" {
		t.Fatalf("cookie value = %q", got)
	}
	if got := SessionTokenFromRequest(nil); got != "" {
		t.Fatalf("nil request = %q", got)
	}
}
