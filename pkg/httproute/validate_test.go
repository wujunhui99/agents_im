package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"

	// Link the contracts the gateway binary links, so protoregistry can resolve
	// rpc route request/response types in this package's tests.
	_ "github.com/wujunhui99/agents_im_protocol/auth/v1"
	_ "github.com/wujunhui99/agents_im_protocol/friends/v1"
	_ "github.com/wujunhui99/agents_im_protocol/groups/v1"
	_ "github.com/wujunhui99/agents_im_protocol/media/v1"
	_ "github.com/wujunhui99/agents_im_protocol/msg/v1"
	_ "github.com/wujunhui99/agents_im_protocol/user/v1"
)

type stubConn struct{}

func (stubConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error { return nil }

func (stubConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("streaming is not used in tests")
}

func okHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(body))
	}
}

func testHandlers() *Handlers {
	handlers := NewHandlers()
	handlers.MustRegister("demo.ok", okHandler("ok"))
	handlers.MustRegister("demo.echo", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.URL.Path))
	})
	return handlers
}

func testCatalog() *Catalog {
	catalog := NewCatalog()
	_ = catalog.Add("identity", stubConn{}, "user.v1.User")
	_ = catalog.Add("identity", stubConn{}, "auth.v1.Auth")
	_ = catalog.Add("social", stubConn{}, "friends.v1.Friends")
	_ = catalog.Add("social", stubConn{}, "groups.v1.Groups")
	return catalog
}

func noAuth() Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc { return next }
}

func buildTableYAML(t *testing.T, document string, options Options) (*Table, error) {
	t.Helper()
	cfg, err := Parse([]byte(document))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if options.Handlers == nil {
		options.Handlers = testHandlers()
	}
	if options.Catalog == nil {
		options.Catalog = testCatalog()
	}
	return validateTable(cfg, options)
}

func TestValidationRejectsBrokenTables(t *testing.T) {
	documents := map[string]struct {
		document string
		want     string
		options  *Options
	}{
		"path conflict": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/friends/:user_id", kind: handler, handler: demo.ok}
  - {id: b, method: GET, path: "/friends/:friend_id", kind: handler, handler: demo.ok}
`,
			want: "conflicts with route",
		},
		"duplicate id": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.ok}
  - {id: a, method: GET, path: "/b", kind: handler, handler: demo.ok}
`,
			want: "is duplicated",
		},
		"unknown handler": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.missing}
`,
			want: "unknown handler",
		},
		"unknown upstream service": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: rpc
    upstream: {service: nope, call: user.v1.User/ExistsByIdentifier}
`,
			want: "unknown upstream service",
		},
		"unknown call": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: rpc
    upstream: {service: identity, call: user.v1.User/NoSuchMethod}
`,
			want: "has no method NoSuchMethod",
		},
		"call not served by alias": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: rpc
    upstream: {service: social, call: user.v1.User/ExistsByIdentifier}
`,
			want: "does not serve user.v1.User",
		},
		"malformed call": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: rpc
    upstream: {service: identity, call: ExistsByIdentifier}
`,
			want: "must be <proto service>/<method>",
		},
		"path param without proto field": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a/:nope
    kind: rpc
    upstream: {service: identity, call: user.v1.User/ExistsByIdentifier}
`,
			want: "path parameter :nope has no field",
		},
		"bad method": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: FETCH, path: "/a", kind: handler, handler: demo.ok}
`,
			want: "not a supported HTTP method",
		},
		"missing handler": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: handler}
`,
			want: "requires handler",
		},
		"rpc without upstream": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: rpc}
`,
			want: "requires upstream",
		},
		"roles without required auth": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
    auth: {required: false, roles: [admin]}
`,
			want: "auth.roles requires auth.required: true",
		},
		"roles without resolver": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
    auth: {required: true, roles: [admin]}
`,
			want: "no role resolver",
		},
		"authenticated route without middleware": {
			document: `
version: 1
defaults: {auth: required}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.ok}
`,
			want:    "no auth middleware",
			options: &Options{},
		},
		"bad timeout": {
			document: `
version: 1
defaults: {auth: public, timeout: 5s}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.ok, timeout: 90s}
`,
			want: "timeout must be in",
		},
		"bad rate limit": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
    rate_limit: {rps: 0, burst: 0}
`,
			want: "rate_limit.rps must be positive",
		},
		"partial parameter segment": {
			document: `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/users/id:name", kind: handler, handler: demo.ok}
`,
			want: "only whole-segment :param",
		},
		"wrong version": {
			document: `
version: 2
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.ok}
`,
			want: "version must be 1",
		},
		"empty routes": {
			document: `
version: 1
routes: []
`,
			want: "at least one route",
		},
	}

	for name, tc := range documents {
		t.Run(name, func(t *testing.T) {
			options := Options{Auth: noAuth()}
			if tc.options != nil {
				options = *tc.options
			}
			_, err := buildTableYAML(t, tc.document, options)
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			var configErr *ConfigError
			if !errors.As(err, &configErr) {
				t.Fatalf("expected *ConfigError, got %T", err)
			}
		})
	}
}

func TestValidationAcceptsStaticOverParamPrecedence(t *testing.T) {
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: friends-get, method: GET, path: "/friends/:user_id", kind: handler, handler: demo.echo}
  - {id: friends-requests, method: GET, path: "/friends/requests", kind: handler, handler: demo.ok}
`, Options{Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/friends/requests", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("static route should win: code=%d body=%q", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/friends/alice", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("param route code=%d", recorder.Code)
	}
}

func TestServeHTTP404And405(t *testing.T) {
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: POST, path: "/a", kind: handler, handler: demo.ok}
`, Options{Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("404 expected, got %d", recorder.Code)
	}
	assertRouteErrorEnvelope(t, recorder, http.StatusNotFound, "NOT_FOUND", "route not found")

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/a", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("405 expected, got %d", recorder.Code)
	}
	if allow := recorder.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow=%q", allow)
	}
	assertRouteErrorEnvelope(t, recorder, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")

	// OPTIONS keeps the existing route-matching semantics: without an explicit
	// OPTIONS route it reports the allowed methods instead of being swallowed.
	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodOptions, "/a", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("OPTIONS without route status = %d, want 405", recorder.Code)
	}
	if allow := recorder.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("OPTIONS Allow=%q, want POST", allow)
	}
	assertRouteErrorEnvelope(t, recorder, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
}

func TestServeHTTPExplicitOptionsRouteStillMatches(t *testing.T) {
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: GET, path: "/a", kind: handler, handler: demo.ok}
  - {id: a-options, method: OPTIONS, path: "/a", kind: handler, handler: demo.ok}
`, Options{Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodOptions, "/a", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("explicit OPTIONS route status=%d body=%q", recorder.Code, recorder.Body.String())
	}
}

func assertRouteErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantCode, wantMessage string) {
	t.Helper()
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode route error envelope: %v; body = %s", err, recorder.Body.String())
	}
	if recorder.Code != wantStatus || envelope.Code != wantCode || envelope.Message != wantMessage || envelope.Data != nil {
		t.Fatalf("route error = status %d envelope %+v; want status %d code %q message %q data nil", recorder.Code, envelope, wantStatus, wantCode, wantMessage)
	}
}

func TestHandlerRouteReceivesPathParams(t *testing.T) {
	handlers := testHandlers()
	handlers.MustRegister("demo.pathparam", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pathvar.Vars(r)["user_id"]))
	})
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: a, method: DELETE, path: "/friends/:user_id", kind: handler, handler: demo.pathparam}
`, Options{Handlers: handlers, Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/friends/alice", nil))
	if recorder.Body.String() != "alice" {
		t.Fatalf("path var=%q", recorder.Body.String())
	}
}

func TestStaticSegmentBeatsParamForGroupMembersMe(t *testing.T) {
	handlers := testHandlers()
	handlers.MustRegister("demo.leave", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("leave")) })
	handlers.MustRegister("demo.kick", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("kick")) })
	table, err := buildTableYAML(t, `
version: 1
defaults: {auth: public}
routes:
  - {id: kick, method: DELETE, path: "/groups/:group_id/members/:user_id", kind: handler, handler: demo.kick}
  - {id: leave, method: DELETE, path: "/groups/:group_id/members/me", kind: handler, handler: demo.leave}
`, Options{Handlers: handlers, Auth: noAuth()})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	for target, want := range map[string]string{
		"/groups/g1/members/me": "leave",
		"/groups/g1/members/u2": "kick",
	} {
		recorder := httptest.NewRecorder()
		table.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, target, nil))
		if recorder.Body.String() != want {
			t.Fatalf("%s body=%q, want %q", target, recorder.Body.String(), want)
		}
	}
}
