package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
)

func authAs(userID string) Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			next(w, r.WithContext(context.WithValue(r.Context(), ctxuser.UserIDClaim, userID)))
		}
	}
}

func rejectingAuth() Middleware {
	return func(_ http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			writeRouteError(r, w, apperror.Unauthenticated("token is required"))
		}
	}
}

type fakeRoles map[string]bool

func (f fakeRoles) HasRole(context.Context, string, string) (bool, error) {
	return f["admin"], nil
}

func TestAuthRequiredIsAppliedPerRoute(t *testing.T) {
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: required}
routes:
  - {id: private, method: GET, path: "/private", kind: handler, handler: demo.ok}
  - {id: public, method: GET, path: "/public", kind: handler, handler: demo.ok, auth: public}
`, Options{Auth: rejectingAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/private", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("private status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/public", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("public status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestRoleResolver(t *testing.T) {
	document := `
version: 1
defaults: {auth: required}
routes:
  - id: admin-route
    method: GET
    path: /admin-only
    kind: handler
    handler: demo.ok
    auth: {required: true, roles: [admin]}
`
	table, err := buildTableYAML(t, document, Options{Auth: authAs("u-1"), Roles: fakeRoles{"admin": true}})
	if err != nil {
		t.Fatalf("build admin: %v", err)
	}
	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin-only", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("allowed status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	table, err = buildTableYAML(t, document, Options{Auth: authAs("u-1"), Roles: fakeRoles{"admin": false}})
	if err != nil {
		t.Fatalf("build non-admin: %v", err)
	}
	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin-only", nil))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("denied status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestRateLimitPerRoute(t *testing.T) {
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - id: limited
    method: GET
    path: /limited
    kind: handler
    handler: demo.ok
    rate_limit: {rps: 0.0001, burst: 1}
  - {id: unlimited, method: GET, path: "/unlimited", kind: handler, handler: demo.ok}
`, Options{Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/limited", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("first status=%d", recorder.Code)
	}

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/limited", nil))
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("second status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope["code"] != "RATE_LIMITED" {
		t.Fatalf("envelope=%v", envelope)
	}

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/unlimited", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unlimited status=%d", recorder.Code)
	}
}

func TestRouteTimeoutReturnsServiceUnavailable(t *testing.T) {
	handlers := testHandlers()
	handlers.MustRegister("demo.slow", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	})
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - id: slow
    method: GET
    path: /slow
    kind: handler
    handler: demo.slow
    timeout: 20ms
`, Options{Handlers: handlers, Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope["code"] != "SERVICE_UNAVAILABLE" || envelope["message"] != TimeoutError {
		t.Fatalf("envelope=%v", envelope)
	}
}

func TestHandlerPanicIsRecovered(t *testing.T) {
	handlers := testHandlers()
	handlers.MustRegister("demo.panic", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: panic, method: GET, path: "/panic", kind: handler, handler: demo.panic}
`, Options{Handlers: handlers, Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if envelope := decodeEnvelope(t, recorder); envelope["code"] != "INTERNAL" {
		t.Fatalf("envelope=%v", envelope)
	}
}
