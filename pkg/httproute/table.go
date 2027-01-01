package routes

import (
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

const codeMethodNotAllowed = "METHOD_NOT_ALLOWED"

// Middleware is the subset of go-zero rest.Middleware the gateway injects
// (JWT + active jti session validation).
type Middleware func(http.HandlerFunc) http.HandlerFunc

// Options are the runtime registries a table is compiled against. They are shared
// by every table version so a hot reload keeps the same connections and handler
// registrations.
type Options struct {
	Handlers *Handlers
	Catalog  *Catalog
	Roles    RoleResolver
	Auth     Middleware
	Limiters *LimiterStore
}

// Table is one compiled, immutable route table version. A reload builds a new
// Table and atomically swaps the pointer; in-flight requests keep the table they
// started with.
type Table struct {
	Version  int
	routes   []*Route
	byID     map[string]*Route
	byMethod map[string][]*Route
	auth     Middleware
	roles    RoleResolver
	limiters *LimiterStore
}

// Stats reports this table's shape.
func (t *Table) Stats() Stats {
	stats := Stats{Version: t.Version, Total: len(t.routes)}
	for _, route := range t.routes {
		switch route.Kind {
		case KindRPC:
			stats.RPC++
		case KindHandler:
			stats.Handler++
		}
	}
	return stats
}

// RouteIDs lists compiled route ids (sorted) for diagnostics and tests.
func (t *Table) RouteIDs() []string {
	ids := make([]string, 0, len(t.routes))
	for _, route := range t.routes {
		ids = append(ids, route.ID)
	}
	sort.Strings(ids)
	return ids
}

// RouteInfo is the externally visible shape of one compiled route.
type RouteInfo struct {
	ID     string
	Method string
	Path   string
	Kind   string
}

// Routes lists compiled routes (YAML order) for diagnostics and tests.
func (t *Table) Routes() []RouteInfo {
	infos := make([]RouteInfo, 0, len(t.routes))
	for _, route := range t.routes {
		infos = append(infos, RouteInfo{ID: route.ID, Method: route.Method, Path: route.Path, Kind: route.Kind})
	}
	return infos
}

// Route returns the compiled route with the given id.
func (t *Table) Route(id string) (*Route, bool) {
	route, ok := t.byID[strings.TrimSpace(id)]
	return route, ok
}

// ServeHTTP dispatches one request against this table. It never mutates the
// table; per-request state (rate limit tokens) lives in the limiter store.
func (t *Table) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, params, allowed := t.match(r.Method, r.URL.Path)
	if route == nil {
		if len(allowed) > 0 {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			response.WriteJSON(w, http.StatusMethodNotAllowed, codeMethodNotAllowed, "method not allowed", nil)
			return
		}
		response.WriteJSON(w, http.StatusNotFound, string(apperror.CodeNotFound), "route not found", nil)
		return
	}
	if len(params) > 0 {
		r = pathvar.WithVars(r, params)
	}
	t.serve(w, r, route)
}

func (t *Table) serve(w http.ResponseWriter, r *http.Request, route *Route) {
	if route.RateLimit != nil && !t.limiters.Allow(route.ID, *route.RateLimit) {
		writeRouteError(r, w, rateLimitedError())
		return
	}

	handler := route.fn
	if len(route.Auth.Roles) > 0 {
		handler = t.requireRoles(route.Auth.Roles, handler)
	}
	if route.Auth.Required {
		handler = t.auth(handler)
	}
	handler = withTimeout(handler, route.Timeout)
	handler(w, r)
}

// match finds the most specific route for method+requestPath. When nothing
// matches but another method would have, it returns the allowed methods so the
// caller can answer 405 instead of 404.
func (t *Table) match(method, requestPath string) (*Route, map[string]string, []string) {
	cleaned := path.Clean("/" + strings.TrimPrefix(requestPath, "/"))
	if cleaned == "." {
		cleaned = "/"
	}
	parts := splitRequestPath(cleaned)

	if routes, ok := t.byMethod[method]; ok {
		for _, route := range routes {
			if params, ok := route.match(parts); ok {
				return route, params, nil
			}
		}
	}

	allowed := make([]string, 0, len(t.byMethod))
	for otherMethod, routes := range t.byMethod {
		if otherMethod == method {
			continue
		}
		for _, route := range routes {
			if _, ok := route.match(parts); ok {
				allowed = append(allowed, otherMethod)
				break
			}
		}
	}
	sort.Strings(allowed)
	return nil, nil, allowed
}

func splitRequestPath(cleaned string) []string {
	if cleaned == "/" || cleaned == "" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
}

func (r *Route) match(parts []string) (map[string]string, bool) {
	if len(r.segments) != len(parts) {
		return nil, false
	}
	var params map[string]string
	for i, seg := range r.segments {
		if seg.param {
			if parts[i] == "" {
				return nil, false
			}
			if params == nil {
				params = make(map[string]string, 1)
			}
			params[seg.value] = parts[i]
			continue
		}
		if seg.value != parts[i] {
			return nil, false
		}
	}
	return params, true
}

// sortRoutesBySpecificity orders each method's routes static-segment-first so the
// first full match is also the most specific one (/friends/requests wins over
// /friends/:user_id, independent of YAML order).
func sortRoutesBySpecificity(byMethod map[string][]*Route) {
	for method := range byMethod {
		routes := byMethod[method]
		sort.SliceStable(routes, func(i, j int) bool {
			return moreSpecific(routes[i], routes[j])
		})
	}
}

func moreSpecific(a, b *Route) bool {
	for i := 0; i < len(a.segments) && i < len(b.segments); i++ {
		aStatic := !a.segments[i].param
		bStatic := !b.segments[i].param
		if aStatic != bStatic {
			return aStatic
		}
	}
	return false
}
