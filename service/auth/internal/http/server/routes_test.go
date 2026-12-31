package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMergedAuthRoutesAreMountedAndOldRoutesAreGone(t *testing.T) {
	env := newTestEnv(t)
	handler := env.server.Handler(nil)

	mounted := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/.well-known/oauth-authorization-server", ""},
		{http.MethodGet, "/.well-known/oauth-protected-resource", ""},
		{http.MethodGet, "/c/auth/oauth/authorize", ""},
		{http.MethodPost, "/c/auth/oauth/authorize", ""},
		{http.MethodPost, "/c/auth/oauth/token", ""},
		{http.MethodPost, "/c/auth/oauth/register", "{}"},
		{http.MethodPost, "/c/auth/oauth/revoke", "token=unknown"},
		{http.MethodGet, "/internal/entitlements/agents", ""},
		{http.MethodPost, "/internal/entitlements/agents", "{}"},
	}
	for _, tc := range mounted {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Fatalf("%s %s is not mounted: status=%d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// The old unprefixed OAuth and backend provider callback routes are gone.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/oauth/authorize"},
		{http.MethodPost, "/oauth/authorize"},
		{http.MethodPost, "/oauth/token"},
		{http.MethodPost, "/oauth/register"},
		{http.MethodPost, "/oauth/revoke"},
		{http.MethodGet, "/auth/google/callback"},
		{http.MethodGet, "/auth/github/callback"},
		{http.MethodGet, "/auth/google/start"},
		{http.MethodPost, "/auth/google/exchange"},
		{http.MethodGet, "/auth/github/start"},
		{http.MethodPost, "/auth/github/exchange"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("old route %s %s status = %d, want 404 body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestProtectedResourceMetadataKeepsIssuerAndResource(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	rec := httptest.NewRecorder()
	env.server.Handler(nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := decodeJSONResponse(t, rec)
	servers, ok := body["authorization_servers"].([]any)
	if !ok || len(servers) != 1 || servers[0] != "https://issuer.example" {
		t.Fatalf("authorization_servers = %v", body["authorization_servers"])
	}
}
