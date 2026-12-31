package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
)

func startOAuthWithReturnTo(t *testing.T, handler http.Handler, provider, returnTo, origin string) (*httptest.ResponseRecorder, socialStartResult) {
	t.Helper()
	rec := socialStartRequest(handler, provider, returnTo, origin)
	if rec.Code != http.StatusOK {
		return rec, socialStartResult{}
	}
	cookieName := googleTransactionCookie
	if provider == "github" {
		cookieName = githubTransactionCookie
	}
	return rec, parseSocialStart(t, rec, cookieName)
}

func TestGoogleReturnToMailOriginUsesMailCompleteAndSetsSharedCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	env := newGoogleEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	handler := env.handler()

	rec, start := startOAuthWithReturnTo(t, handler, "google", "https://mail.agtim.io/", "https://mail.agtim.io")
	if rec.Code != http.StatusOK {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	if start.cookie == nil || start.cookie.Domain != "agtim.io" || !start.cookie.HttpOnly || !start.cookie.Secure || start.cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("transaction cookie = %+v, want shared Domain=agtim.io HttpOnly Secure Lax", start.cookie)
	}
	if start.state == "" {
		t.Fatal("start did not include state")
	}
	if got := start.authorizationURL.Query().Get("redirect_uri"); got != env.fake.RedirectURL {
		t.Fatalf("redirect_uri = %q, want SPA complete %q", got, env.fake.RedirectURL)
	}
	env.fake.Claims.Nonce = start.nonce
	env.fake.CodeChallenge = start.challenge

	exchangeRec := socialExchangeRequestForTest(handler, "google", env.fake.Code, start.state, "", start.cookie, "https://mail.agtim.io")
	data := decodeSocialAuthData(t, exchangeRec)
	if data.Token == "" || data.Email == "" {
		t.Fatalf("exchange payload = %+v", data)
	}
	exchangeCookie := sessionCookieFromResponse(exchangeRec)
	if exchangeCookie == nil || exchangeCookie.Domain != "agtim.io" || exchangeCookie.Value != data.Token {
		t.Fatalf("exchange session cookie = %+v", exchangeCookie)
	}
	var hint *http.Cookie
	for _, cookie := range exchangeRec.Result().Cookies() {
		if cookie.Name == auth.HumanSessionHintCookieName && cookie.Domain == "agtim.io" {
			hint = cookie
		}
	}
	if hint == nil || hint.Value != "1" || hint.HttpOnly {
		t.Fatalf("SSO hint cookie = %+v", hint)
	}
	if got := exchangeRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("exchange Cache-Control = %q", got)
	}
}

func TestGoogleStartRejectsDisallowedReturnTo(t *testing.T) {
	env := newGoogleEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	for _, raw := range []string{
		"https://evil.example/",
		"https://mail.agtim.io.evil.example/",
		"//evil.example",
		"https://mail.agtim.io/path",
		"javascript:alert(1)",
	} {
		rec, _ := startOAuthWithReturnTo(t, env.handler(), "google", raw, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("return_to %q status = %d body=%s", raw, rec.Code, rec.Body.String())
		}
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == googleTransactionCookie {
				t.Fatalf("return_to %q set a transaction cookie", raw)
			}
		}
	}
}

func TestGitHubReturnToMailOriginUsesMailCompleteAndSetsSharedCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	env := newGitHubEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	handler := env.handler()

	rec, start := startOAuthWithReturnTo(t, handler, "github", "https://mail.agtim.io/", "https://mail.agtim.io")
	if rec.Code != http.StatusOK {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	if start.cookie == nil || start.cookie.Domain != "agtim.io" || !start.cookie.HttpOnly || !start.cookie.Secure || start.cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("transaction cookie = %+v, want shared Domain=agtim.io HttpOnly Secure Lax", start.cookie)
	}
	if start.state == "" {
		t.Fatal("start did not include state")
	}
	if got := start.authorizationURL.Query().Get("redirect_uri"); got != env.fake.RedirectURL {
		t.Fatalf("redirect_uri = %q, want SPA complete %q", got, env.fake.RedirectURL)
	}
	exchangeRec := socialExchangeRequestForTest(handler, "github", env.fake.Code, start.state, "", start.cookie, "https://mail.agtim.io")
	data := decodeSocialAuthData(t, exchangeRec)
	if data.Token == "" || data.Email != "octocat@example.test" {
		t.Fatalf("exchange payload = %+v", data)
	}
	if exchangeCookie := sessionCookieFromResponse(exchangeRec); exchangeCookie == nil || exchangeCookie.Domain != "agtim.io" || exchangeCookie.Value != data.Token {
		t.Fatalf("exchange session cookie = %+v", exchangeCookie)
	}
}

func TestGitHubStartRejectsDisallowedReturnTo(t *testing.T) {
	env := newGitHubEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	rec, _ := startOAuthWithReturnTo(t, env.handler(), "github", "https://evil.example/", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestReturnOriginAllowlist(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	s := New(config.Config{
		DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example",
		WebBaseURL: "https://agtim.io", MailWebBaseURL: "https://mail.agtim.io",
		TokenAuth: config.Config{}.TokenAuth,
	}, newFakeStore(), nil, nil)
	if _, ok := s.resolveReturnOrigin("https://mail.agtim.io/"); !ok {
		t.Fatal("mail origin should be allowed")
	}
	if _, ok := s.resolveReturnOrigin("https://agtim.io"); !ok {
		t.Fatal("web origin should be allowed")
	}
	for _, raw := range []string{"https://evil.example/", "https://mail.agtim.io.evil.example/", "https://mail.agtim.io/path", "http://mail.agtim.io"} {
		if _, ok := s.resolveReturnOrigin(raw); ok {
			t.Fatalf("origin %q should be rejected", raw)
		}
	}
	// Request origins include the issuer and provider redirect origins, and
	// reject non-allowlisted exact origins.
	allowed := s.allowedRequestOrigins()
	if _, ok := allowed["https://issuer.example"]; !ok {
		t.Fatal("issuer origin should be an allowed request origin")
	}
	if _, ok := allowed["https://agtim.io"]; !ok {
		t.Fatal("web origin should be an allowed request origin")
	}
	if _, ok := allowed["https://evil.example"]; ok {
		t.Fatal("evil origin must not be allowlisted")
	}
	c := New(config.Config{
		DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example",
		WebBaseURL: "https://agtim.io",
		Google:     config.GoogleOIDCConfig{CompleteURL: "https://uat.example/c/auth/google/complete"},
	}, newFakeStore(), nil, nil)
	if _, ok := c.resolveReturnOrigin("https://uat.example"); !ok {
		t.Fatal("CompleteURL origin should be allowed for return_to")
	}
}

func mustJSON(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
