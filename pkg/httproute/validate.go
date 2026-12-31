package routes

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	routeIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	pathParamPattern = regexp.MustCompile(`^:[A-Za-z_][A-Za-z0-9_]*$`)
	validMethods     = map[string]bool{
		http.MethodGet:     true,
		http.MethodPost:    true,
		http.MethodPut:     true,
		http.MethodPatch:   true,
		http.MethodDelete:  true,
		http.MethodHead:    true,
		http.MethodOptions: true,
	}
)

// ConfigError aggregates every problem found in one route table so operators can
// fix the ConfigMap in one pass instead of chasing one error per reload.
type ConfigError struct {
	Issues []string
}

func (e *ConfigError) Error() string {
	if e == nil {
		return ""
	}
	return "invalid routes config:\n  - " + strings.Join(e.Issues, "\n  - ")
}

// segment is one compiled path segment: either a literal or a :param capture.
type segment struct {
	value string
	param bool
}

// AuthPolicy is the resolved (defaults + route) authentication policy.
type AuthPolicy struct {
	Required bool
	Roles    []string
}

// Route is one compiled, servable route.
type Route struct {
	ID        string
	Method    string
	Path      string
	Kind      string
	Handler   string
	Upstream  Upstream
	Auth      AuthPolicy
	Timeout   time.Duration
	RateLimit *RateLimit

	segments []segment
	fn       http.HandlerFunc
}

// Stats summarises a live table.
type Stats struct {
	Version int
	Total   int
	RPC     int
	Handler int
}

func (r *Route) shapeKey() string {
	var builder strings.Builder
	builder.WriteString(r.Method)
	builder.WriteString("|")
	for _, seg := range r.segments {
		if seg.param {
			builder.WriteString("/{}")
			continue
		}
		builder.WriteString("/")
		builder.WriteString(seg.value)
	}
	return builder.String()
}

// parsePath compiles a route path into segments. Only whole-segment :params are
// supported; wildcards are deliberately rejected because they would make the
// conflict rules ambiguous.
func parsePath(raw string) ([]segment, string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return nil, "", fmt.Errorf("path is required")
	}
	if !strings.HasPrefix(path, "/") {
		return nil, "", fmt.Errorf("path %q must start with /", raw)
	}
	if strings.ContainsAny(path, "?#") {
		return nil, "", fmt.Errorf("path %q must not contain a query or fragment", raw)
	}
	if strings.Contains(path, "*") {
		return nil, "", fmt.Errorf("path %q must not contain a wildcard", raw)
	}
	if path != "/" && strings.HasSuffix(path, "/") {
		return nil, "", fmt.Errorf("path %q must not end with /", raw)
	}
	if strings.Contains(path, "//") {
		return nil, "", fmt.Errorf("path %q must not contain //", raw)
	}
	if path == "/" {
		return nil, "/", nil
	}

	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	segments := make([]segment, 0, len(parts))
	params := make(map[string]bool, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, "", fmt.Errorf("path %q contains an empty segment", raw)
		}
		if strings.HasPrefix(part, ":") {
			if !pathParamPattern.MatchString(part) {
				return nil, "", fmt.Errorf("path %q has invalid parameter %q", raw, part)
			}
			name := strings.TrimPrefix(part, ":")
			if params[name] {
				return nil, "", fmt.Errorf("path %q repeats parameter :%s", raw, name)
			}
			params[name] = true
			segments = append(segments, segment{value: name, param: true})
			continue
		}
		if strings.Contains(part, ":") {
			return nil, "", fmt.Errorf("path %q has a partial parameter segment %q (only whole-segment :param is supported)", raw, part)
		}
		segments = append(segments, segment{value: part})
	}
	return segments, path, nil
}

// validateTable structurally validates cfg and compiles every route. A route is
// only compiled after its own structural checks pass, so issues from one bad
// route do not hide the rest.
func validateTable(cfg *Config, opts Options) (*Table, error) {
	if cfg == nil {
		return nil, &ConfigError{Issues: []string{"routes config is nil"}}
	}
	issues := make([]string, 0)
	if cfg.Version != Version {
		issues = append(issues, fmt.Sprintf("version must be %d, got %d", Version, cfg.Version))
	}
	if len(cfg.Routes) == 0 {
		issues = append(issues, "routes must contain at least one route")
	}
	if opts.Handlers == nil {
		issues = append(issues, "handler registry is not configured")
	}
	if opts.Catalog == nil {
		issues = append(issues, "upstream catalog is not configured")
	}

	defaultTimeout := DefaultTimeout
	if cfg.Defaults.Timeout != nil {
		defaultTimeout = cfg.Defaults.Timeout.Value()
	}
	if defaultTimeout <= 0 || defaultTimeout > MaxTimeout {
		issues = append(issues, fmt.Sprintf("defaults.timeout must be in (0, %s], got %s", MaxTimeout, defaultTimeout))
	}
	emitDefaultValues := true
	if cfg.Defaults.EmitDefaultValues != nil {
		emitDefaultValues = *cfg.Defaults.EmitDefaultValues
	}
	defaultAuth := AuthPolicy{Required: true, Roles: append([]string(nil), cfg.Defaults.Auth.Roles...)}
	if cfg.Defaults.Auth.Required != nil {
		defaultAuth.Required = *cfg.Defaults.Auth.Required
	}
	for i, role := range defaultAuth.Roles {
		role = strings.TrimSpace(role)
		if role == "" {
			issues = append(issues, fmt.Sprintf("defaults.auth.roles[%d] must not be empty", i))
		}
		defaultAuth.Roles[i] = role
	}

	table := &Table{
		Version:  cfg.Version,
		byID:     make(map[string]*Route, len(cfg.Routes)),
		byMethod: make(map[string][]*Route),
		auth:     opts.Auth,
		roles:    opts.Roles,
		limiters: opts.Limiters,
	}
	if table.limiters == nil {
		table.limiters = NewLimiterStore()
	}

	shapes := make(map[string]string, len(cfg.Routes))
	for index, raw := range cfg.Routes {
		label := fmt.Sprintf("routes[%d]", index)
		if id := strings.TrimSpace(raw.ID); id != "" {
			label = fmt.Sprintf("routes[%d] (%s)", index, id)
		}
		routeIssues := make([]string, 0)
		route := &Route{
			ID:      strings.TrimSpace(raw.ID),
			Method:  strings.ToUpper(strings.TrimSpace(raw.Method)),
			Path:    strings.TrimSpace(raw.Path),
			Kind:    strings.ToLower(strings.TrimSpace(raw.Kind)),
			Handler: strings.TrimSpace(raw.Handler),
			Auth:    defaultAuth,
			Timeout: defaultTimeout,
		}
		if raw.Upstream != nil {
			route.Upstream = Upstream{
				Service: strings.TrimSpace(raw.Upstream.Service),
				Call:    strings.TrimSpace(raw.Upstream.Call),
			}
		}

		if route.ID == "" {
			routeIssues = append(routeIssues, "id is required")
		} else if !routeIDPattern.MatchString(route.ID) {
			routeIssues = append(routeIssues, fmt.Sprintf("id %q must match %s", route.ID, routeIDPattern))
		} else if _, exists := table.byID[route.ID]; exists {
			routeIssues = append(routeIssues, fmt.Sprintf("id %q is duplicated", route.ID))
		}

		if !validMethods[route.Method] {
			routeIssues = append(routeIssues, fmt.Sprintf("method %q is not a supported HTTP method", raw.Method))
		}

		segments, normalizedPath, err := parsePath(raw.Path)
		if err != nil {
			routeIssues = append(routeIssues, err.Error())
		} else {
			route.segments = segments
			route.Path = normalizedPath
		}

		switch route.Kind {
		case KindRPC:
			if route.Handler != "" {
				routeIssues = append(routeIssues, "kind: rpc must not set handler")
			}
			if raw.Upstream == nil {
				routeIssues = append(routeIssues, "kind: rpc requires upstream{service, call}")
			}
		case KindHandler:
			if raw.Upstream != nil {
				routeIssues = append(routeIssues, "kind: handler must not set upstream")
			}
			if route.Handler == "" {
				routeIssues = append(routeIssues, "kind: handler requires handler")
			} else if opts.Handlers != nil {
				if _, ok := opts.Handlers.Lookup(route.Handler); !ok {
					routeIssues = append(routeIssues, fmt.Sprintf("unknown handler %q; registered handlers: %s", route.Handler, strings.Join(opts.Handlers.Names(), ", ")))
				}
			}
		default:
			routeIssues = append(routeIssues, fmt.Sprintf("kind %q must be %q or %q", raw.Kind, KindRPC, KindHandler))
		}

		if raw.Timeout != nil {
			route.Timeout = raw.Timeout.Value()
		}
		if route.Timeout <= 0 || route.Timeout > MaxTimeout {
			routeIssues = append(routeIssues, fmt.Sprintf("timeout must be in (0, %s], got %s", MaxTimeout, route.Timeout))
		}

		if raw.RateLimit != nil {
			rateLimit := *raw.RateLimit
			if rateLimit.RPS <= 0 {
				routeIssues = append(routeIssues, fmt.Sprintf("rate_limit.rps must be positive, got %v", rateLimit.RPS))
			}
			if rateLimit.Burst < 1 {
				routeIssues = append(routeIssues, fmt.Sprintf("rate_limit.burst must be at least 1, got %d", rateLimit.Burst))
			}
			route.RateLimit = &rateLimit
		}

		if raw.Auth.Required != nil {
			route.Auth.Required = *raw.Auth.Required
		}
		if len(raw.Auth.Roles) > 0 {
			route.Auth.Roles = make([]string, 0, len(raw.Auth.Roles))
			for i, role := range raw.Auth.Roles {
				role = strings.TrimSpace(role)
				if role == "" {
					routeIssues = append(routeIssues, fmt.Sprintf("auth.roles[%d] must not be empty", i))
					continue
				}
				route.Auth.Roles = append(route.Auth.Roles, role)
			}
		}
		if len(route.Auth.Roles) > 0 {
			if !route.Auth.Required {
				routeIssues = append(routeIssues, "auth.roles requires auth.required: true")
			}
			if opts.Roles == nil {
				routeIssues = append(routeIssues, "auth.roles is set but no role resolver is configured")
			}
		}
		if route.Auth.Required && opts.Auth == nil {
			routeIssues = append(routeIssues, "auth.required is true but no auth middleware is configured")
		}

		if len(routeIssues) == 0 {
			key := route.shapeKey()
			if previous, exists := shapes[key]; exists {
				routeIssues = append(routeIssues, fmt.Sprintf("path %s %s conflicts with route %q", route.Method, route.Path, previous))
			} else {
				shapes[key] = route.ID
			}
		}

		if len(routeIssues) == 0 {
			if err := compileRoute(route, opts, emitDefaultValues); err != nil {
				routeIssues = append(routeIssues, err.Error())
			}
		}

		for _, issue := range routeIssues {
			issues = append(issues, label+": "+issue)
		}
		if len(routeIssues) == 0 {
			table.byID[route.ID] = route
			table.routes = append(table.routes, route)
			table.byMethod[route.Method] = append(table.byMethod[route.Method], route)
		}
	}

	if len(issues) > 0 {
		return nil, &ConfigError{Issues: issues}
	}

	sortRoutesBySpecificity(table.byMethod)
	return table, nil
}

// compileRoute resolves the concrete handler for a validated route.
func compileRoute(route *Route, opts Options, emitDefaultValues bool) error {
	switch route.Kind {
	case KindHandler:
		fn, ok := opts.Handlers.Lookup(route.Handler)
		if !ok {
			return fmt.Errorf("unknown handler %q", route.Handler)
		}
		route.fn = fn
		return nil
	case KindRPC:
		conn, method, err := opts.Catalog.Resolve(route.Upstream)
		if err != nil {
			return err
		}
		if err := validatePathParams(route, method.Input()); err != nil {
			return err
		}
		route.fn = newTranscoder(conn, method, emitDefaultValues)
		return nil
	default:
		return fmt.Errorf("unsupported kind %q", route.Kind)
	}
}
