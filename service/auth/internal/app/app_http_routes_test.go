package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The merged HTTP face keeps OAuth/social, internal, probes and metrics on
// the OAuth mux while dispatching /c/auth/*, /agent/auth/* and
// /agent/credentials/* to the hosted auth/user BFF route table.
func TestHTTPMuxDispatchesOAuthAndBFF(t *testing.T) {
	a, err := New(testAppConfig(t))
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer func() { _ = a.Close() }()
	handler := a.HTTPHandler()

	statusCases := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		// Probes / metrics / discovery stay on the OAuth mux.
		{"healthz", http.MethodGet, "/healthz", http.StatusOK},
		{"metrics", http.MethodGet, "/metrics", http.StatusOK},
		{"oauth discovery", http.MethodGet, "/.well-known/oauth-authorization-server", http.StatusOK},
		{"protected resource", http.MethodGet, "/.well-known/oauth-protected-resource", http.StatusOK},
		{"oauth token", http.MethodPost, "/c/auth/oauth/token", http.StatusBadRequest},
		// Social login paths still reach the OAuth server (unconfigured => 503).
		{"google start", http.MethodGet, "/c/auth/google/start", http.StatusServiceUnavailable},
		{"google exchange", http.MethodPost, "/c/auth/google/exchange", http.StatusServiceUnavailable},
		{"github start", http.MethodGet, "/c/auth/github/start", http.StatusServiceUnavailable},
		{"github exchange", http.MethodPost, "/c/auth/github/exchange", http.StatusServiceUnavailable},
		// BFF protected routes: new prefixes are reachable and require identity.
		{"get me", http.MethodGet, "/c/auth/me", http.StatusUnauthorized},
		{"patch me", http.MethodPatch, "/c/auth/me", http.StatusUnauthorized},
		{"my agents", http.MethodGet, "/c/auth/me/agents", http.StatusUnauthorized},
		{"passkey list", http.MethodGet, "/c/auth/passkey/credentials", http.StatusUnauthorized},
		{"credential rotate", http.MethodPost, "/agent/credentials/rotate", http.StatusUnauthorized},
		{"credential revoke", http.MethodPost, "/agent/credentials/revoke", http.StatusUnauthorized},
		// Public BFF routes exist (wrong method => 405 from the route table).
		{"register route", http.MethodGet, "/c/auth/register", http.StatusMethodNotAllowed},
		{"users route", http.MethodGet, "/c/auth/users", http.StatusMethodNotAllowed},
		{"agent login route", http.MethodGet, "/agent/auth/login", http.StatusMethodNotAllowed},
		{"credential rotate route", http.MethodGet, "/agent/credentials/rotate", http.StatusMethodNotAllowed},
		// Old api-gateway paths are no longer served anywhere.
		{"old register", http.MethodPost, "/auth/register", http.StatusNotFound},
		{"old session", http.MethodGet, "/auth/session", http.StatusNotFound},
		{"old logout", http.MethodPost, "/auth/logout", http.StatusNotFound},
		{"old me", http.MethodGet, "/me", http.StatusNotFound},
		{"old users", http.MethodGet, "/users", http.StatusNotFound},
		{"old accounts", http.MethodPost, "/accounts", http.StatusNotFound},
		{"old users exists", http.MethodGet, "/users/exists", http.StatusNotFound},
		{"old accounts exists", http.MethodGet, "/accounts/exists", http.StatusNotFound},
		{"unknown bff", http.MethodGet, "/c/auth/unknown", http.StatusNotFound},
	}
	for _, tc := range statusCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%s %s = %d body=%s, want %d", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	// BFF failures use the old api-gateway error envelope, not plain text.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/c/auth/me", nil))
	if !strings.Contains(rec.Body.String(), `"code":"UNAUTHENTICATED"`) {
		t.Fatalf("GET /c/auth/me body = %s, want UNAUTHENTICATED envelope", rec.Body.String())
	}
	// OAuth token endpoint answers with an OAuth error object, untouched by
	// the BFF error envelope handler.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/token", strings.NewReader("grant_type=bogus"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("POST /c/auth/oauth/token = %d body=%s, want 400 OAuth error", rec.Code, rec.Body.String())
	}
}
