package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
)

func startOAuthWithReturnTo(t *testing.T, handler http.Handler, provider, returnTo string) (*httptest.ResponseRecorder, *url.URL) {
	t.Helper()
	target := "/auth/" + provider + "/start?return_to=" + url.QueryEscape(returnTo)
	// The start request must look like it came from mail.agtim.io for the
	// return-origin allowlist; the handler never trusts Host, only return_to.
	req := httptest.NewRequest(http.MethodGet, "https://mail.agtim.io"+target, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		return rec, nil
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse start location: %v", err)
	}
	return rec, location
}

func sessionCookieFromResponse(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.HumanSessionCookieName && cookie.MaxAge > 0 {
			return cookie
		}
	}
	return nil
}

func TestGoogleReturnToMailOriginUsesMailCompleteAndSetsSharedCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	env := newGoogleEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	handler := env.handler()

	rec, location := startOAuthWithReturnTo(t, handler, "google", "https://mail.agtim.io/")
	if rec.Code != http.StatusFound {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	var stateCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == googleStateCookie {
			stateCookie = cookie
		}
	}
	if stateCookie == nil || stateCookie.Domain != "agtim.io" {
		t.Fatalf("state cookie = %+v, want shared Domain=agtim.io", stateCookie)
	}
	state := location.Query().Get("state")
	if state == "" {
		t.Fatal("start did not include state")
	}
	env.fake.Claims.Nonce = location.Query().Get("nonce")
	env.fake.CodeChallenge = location.Query().Get("code_challenge")

	callbackReq := httptest.NewRequest(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(env.fake.Code), nil)
	callbackReq.AddCookie(stateCookie)
	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status = %d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	complete, err := url.Parse(callbackRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse complete location: %v", err)
	}
	if complete.Scheme != "https" || complete.Host != "mail.agtim.io" || complete.Path != "/auth/google/complete" {
		t.Fatalf("complete location = %s, want https://mail.agtim.io/auth/google/complete", complete.String())
	}
	loginCode := complete.Query().Get("code")
	if loginCode == "" {
		t.Fatal("callback did not include a login code")
	}
	callbackCookie := sessionCookieFromResponse(callbackRec)
	if callbackCookie == nil || callbackCookie.Domain != "agtim.io" || !callbackCookie.HttpOnly || !callbackCookie.Secure {
		t.Fatalf("callback session cookie = %+v", callbackCookie)
	}

	exchangeReq := httptest.NewRequest(http.MethodPost, "/auth/google/exchange", strings.NewReader(`{"code":`+mustJSON(loginCode)+`}`))
	exchangeReq.Header.Set("Content-Type", "application/json")
	exchangeRec := httptest.NewRecorder()
	handler.ServeHTTP(exchangeRec, exchangeReq)
	if exchangeRec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", exchangeRec.Code, exchangeRec.Body.String())
	}
	var envelope struct {
		Data authData `json:"data"`
	}
	if err := json.Unmarshal(exchangeRec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode exchange: %v", err)
	}
	exchangeCookie := sessionCookieFromResponse(exchangeRec)
	if exchangeCookie == nil || exchangeCookie.Domain != "agtim.io" || exchangeCookie.Value != envelope.Data.Token {
		t.Fatalf("exchange session cookie = %+v, token match=%v", exchangeCookie, exchangeCookie != nil && exchangeCookie.Value == envelope.Data.Token)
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
		rec, _ := startOAuthWithReturnTo(t, env.handler(), "google", raw)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("return_to %q status = %d body=%s", raw, rec.Code, rec.Body.String())
		}
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == googleStateCookie {
				t.Fatalf("return_to %q set a state cookie", raw)
			}
		}
	}
}

func TestGitHubReturnToMailOriginUsesMailCompleteAndSetsSharedCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	env := newGitHubEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	handler := env.handler()

	rec, location := startOAuthWithReturnTo(t, handler, "github", "https://mail.agtim.io/")
	if rec.Code != http.StatusFound {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	var stateCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == githubStateCookie {
			stateCookie = cookie
		}
	}
	if stateCookie == nil || stateCookie.Domain != "agtim.io" {
		t.Fatalf("state cookie = %+v, want shared Domain=agtim.io", stateCookie)
	}
	state := location.Query().Get("state")
	callbackReq := httptest.NewRequest(http.MethodGet, "/auth/github/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(env.fake.Code), nil)
	callbackReq.AddCookie(stateCookie)
	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status = %d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	complete, err := url.Parse(callbackRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse complete location: %v", err)
	}
	if complete.Scheme != "https" || complete.Host != "mail.agtim.io" || complete.Path != "/auth/github/complete" {
		t.Fatalf("complete location = %s, want https://mail.agtim.io/auth/github/complete", complete.String())
	}
	loginCode := complete.Query().Get("code")
	if loginCode == "" {
		t.Fatal("callback did not include a login code")
	}
	if callbackCookie := sessionCookieFromResponse(callbackRec); callbackCookie == nil || callbackCookie.Domain != "agtim.io" {
		t.Fatalf("callback session cookie = %+v", callbackCookie)
	}

	rec, data := env.exchange(t, loginCode)
	if rec.Code != http.StatusOK || data == nil {
		t.Fatalf("exchange status = %d", rec.Code)
	}
	if exchangeCookie := sessionCookieFromResponse(rec); exchangeCookie == nil || exchangeCookie.Domain != "agtim.io" || exchangeCookie.Value != data.Token {
		t.Fatalf("exchange session cookie = %+v", exchangeCookie)
	}
}

func TestGitHubStartRejectsDisallowedReturnTo(t *testing.T) {
	env := newGitHubEnv(t)
	env.server.cfg.MailWebBaseURL = "https://mail.agtim.io"
	rec, _ := startOAuthWithReturnTo(t, env.handler(), "github", "https://evil.example/")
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
}

func mustJSON(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
