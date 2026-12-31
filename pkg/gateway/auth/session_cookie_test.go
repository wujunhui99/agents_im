package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestSetSessionTokenWritesHostOnlyHttpOnlyCookieWithoutSharedDomain(t *testing.T) {
	t.Setenv(envSessionCookieDomain, "")
	rec := httptest.NewRecorder()
	expiresAt := time.Now().Add(time.Hour)
	SetSessionToken(rec, "jwt-token", expiresAt)

	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookies = %d, want session + hint", len(cookies))
	}
	cookie := findCookie(cookies, HumanSessionCookieName)
	if cookie == nil || cookie.Value != "jwt-token" {
		t.Fatalf("session cookie = %+v", cookie)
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
	hint := findCookie(cookies, HumanSessionHintCookieName)
	if hint == nil || hint.Value != "1" || hint.HttpOnly || !hint.Secure || hint.Domain != "" {
		t.Fatalf("hint cookie = %+v", hint)
	}
}

func TestSetSessionTokenSharesCookieAcrossAgtimSubdomains(t *testing.T) {
	t.Setenv(envSessionCookieDomain, ".agtim.io")
	rec := httptest.NewRecorder()
	SetSessionToken(rec, "jwt-token", time.Now().Add(time.Hour))

	cookies := rec.Result().Cookies()
	var session, hint *http.Cookie
	// The legacy host-only session cookie is expired in the same response so the
	// browser cannot keep two cookies with the same name.
	var expiredLegacy bool
	for _, cookie := range cookies {
		if cookie.Name == HumanSessionCookieName && cookie.Domain == "" && cookie.MaxAge < 0 {
			expiredLegacy = true
		}
		if cookie.Name == HumanSessionCookieName && cookie.Domain == "agtim.io" && cookie.MaxAge > 0 {
			session = cookie
		}
		if cookie.Name == HumanSessionHintCookieName && cookie.Domain == "agtim.io" && cookie.MaxAge > 0 {
			hint = cookie
		}
	}
	if session == nil || session.Value != "jwt-token" {
		t.Fatalf("session cookie = %+v, want Domain=agtim.io", session)
	}
	if hint == nil || hint.HttpOnly || hint.Value != "1" {
		t.Fatalf("hint cookie = %+v, want readable shared-domain marker", hint)
	}
	if !expiredLegacy {
		t.Fatal("legacy host-only session cookie was not expired")
	}
}

func TestClearSessionTokenExpiresSharedAndHostOnlyCookies(t *testing.T) {
	t.Setenv(envSessionCookieDomain, "agtim.io")
	rec := httptest.NewRecorder()
	ClearSessionToken(rec)

	cookies := rec.Result().Cookies()
	var sessionHost, sessionShared, hintHost, hintShared bool
	for _, cookie := range cookies {
		if cookie.MaxAge >= 0 {
			t.Fatalf("cookie not expired: %+v", cookie)
		}
		switch {
		case cookie.Name == HumanSessionCookieName && cookie.Domain == "":
			sessionHost = true
		case cookie.Name == HumanSessionCookieName && cookie.Domain == "agtim.io":
			sessionShared = true
		case cookie.Name == HumanSessionHintCookieName && cookie.Domain == "":
			hintHost = true
		case cookie.Name == HumanSessionHintCookieName && cookie.Domain == "agtim.io":
			hintShared = true
		}
	}
	if !sessionHost || !sessionShared || !hintHost || !hintShared {
		t.Fatalf("clear cookies = host %v shared %v hintHost %v hintShared %v", sessionHost, sessionShared, hintHost, hintShared)
	}
}

func TestSessionCookieDomainValidation(t *testing.T) {
	for _, value := range []string{"", ".agtim.io", "agtim.io", "mail.agtim.io"} {
		t.Setenv(envSessionCookieDomain, value)
		if err := ValidateSessionCookieConfig(); err != nil {
			t.Fatalf("valid %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"https://agtim.io", "agtim.io/path", "bad domain", "agtim..io", "-bad.io"} {
		t.Setenv(envSessionCookieDomain, value)
		if err := ValidateSessionCookieConfig(); err == nil {
			t.Fatalf("invalid %q accepted", value)
		}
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
