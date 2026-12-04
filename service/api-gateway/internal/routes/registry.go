package routes

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// Handlers is the in-code registry of escape-hatch handlers addressable from the
// route table by name (kind: handler). Registration names are part of the
// deployable contract: renaming one is a deliberate breaking change and a route
// pointing at an unknown name fails the whole table load.
type Handlers struct {
	mu sync.RWMutex
	m  map[string]http.HandlerFunc
}

// NewHandlers returns an empty registry.
func NewHandlers() *Handlers {
	return &Handlers{m: make(map[string]http.HandlerFunc)}
}

// Register adds one handler name. Duplicate names are programmer errors surfaced
// instead of silently overwriting.
func (h *Handlers) Register(name string, fn http.HandlerFunc) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("handler name must not be empty")
	}
	if fn == nil {
		return fmt.Errorf("handler %q is nil", name)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil {
		h.m = make(map[string]http.HandlerFunc)
	}
	if _, exists := h.m[name]; exists {
		return fmt.Errorf("handler %q is already registered", name)
	}
	h.m[name] = fn
	return nil
}

// MustRegister is Register for static wiring, where a conflict means the binary
// itself is misconfigured.
func (h *Handlers) MustRegister(name string, fn http.HandlerFunc) {
	if err := h.Register(name, fn); err != nil {
		panic(err)
	}
}

// Lookup resolves a registered handler by name.
func (h *Handlers) Lookup(name string) (http.HandlerFunc, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	fn, ok := h.m[strings.TrimSpace(name)]
	return fn, ok
}

// Names lists registered handler names (sorted) for diagnostics.
func (h *Handlers) Names() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	names := make([]string, 0, len(h.m))
	for name := range h.m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Catalog is the upstream allowlist: logical service alias -> proto service ->
// live gRPC connection. Only calls reachable through this catalog can be
// transcoded, so a route table typo or a call outside the contract is rejected at
// load time instead of at request time.
type Catalog struct {
	mu       sync.RWMutex
	services map[string]map[string]grpc.ClientConnInterface
}

// NewCatalog returns an empty upstream catalog.
func NewCatalog() *Catalog {
	return &Catalog{services: make(map[string]map[string]grpc.ClientConnInterface)}
}

// Add registers conn as the transport for one or more proto services under a
// logical alias. Add may be called repeatedly for the same alias when a domain
// is served by more than one connection (e.g. identity: user.v1.User + auth.v1.Auth).
func (c *Catalog) Add(alias string, conn grpc.ClientConnInterface, protoServices ...string) error {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return fmt.Errorf("catalog alias must not be empty")
	}
	if conn == nil {
		return fmt.Errorf("catalog alias %q has no connection", alias)
	}
	if len(protoServices) == 0 {
		return fmt.Errorf("catalog alias %q must declare at least one proto service", alias)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.services == nil {
		c.services = make(map[string]map[string]grpc.ClientConnInterface)
	}
	entry := c.services[alias]
	if entry == nil {
		entry = make(map[string]grpc.ClientConnInterface)
		c.services[alias] = entry
	}
	for _, service := range protoServices {
		service = strings.TrimSpace(service)
		if service == "" {
			return fmt.Errorf("catalog alias %q declares an empty proto service", alias)
		}
		if previous, exists := entry[service]; exists && previous != conn {
			return fmt.Errorf("catalog alias %q already routes %s through another connection", alias, service)
		}
		entry[service] = conn
	}
	return nil
}

// Resolve validates one upstream call against the catalog and the linked proto
// descriptors, returning the connection and the unary method to invoke.
func (c *Catalog) Resolve(upstream Upstream) (grpc.ClientConnInterface, protoreflect.MethodDescriptor, error) {
	service := strings.TrimSpace(upstream.Service)
	call := strings.TrimSpace(upstream.Call)
	if service == "" {
		return nil, nil, fmt.Errorf("upstream.service is required")
	}
	if call == "" {
		return nil, nil, fmt.Errorf("upstream.call is required")
	}
	protoService, methodName, err := splitCall(call)
	if err != nil {
		return nil, nil, err
	}

	c.mu.RLock()
	entry, ok := c.services[service]
	c.mu.RUnlock()
	if !ok || len(entry) == 0 {
		return nil, nil, fmt.Errorf("unknown upstream service %q; allowed: %s", service, strings.Join(c.Aliases(), ", "))
	}
	conn, ok := entry[protoService]
	if !ok {
		return nil, nil, fmt.Errorf("upstream service %q does not serve %s; served: %s",
			service, protoService, strings.Join(sortedKeys(entry), ", "))
	}

	descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(protoService))
	if err != nil {
		return nil, nil, fmt.Errorf("proto service %q is not linked into the gateway: %w", protoService, err)
	}
	serviceDescriptor, ok := descriptor.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, nil, fmt.Errorf("%s is not a proto service descriptor", protoService)
	}
	method := serviceDescriptor.Methods().ByName(protoreflect.Name(methodName))
	if method == nil {
		return nil, nil, fmt.Errorf("proto service %s has no method %s", protoService, methodName)
	}
	if method.IsStreamingClient() || method.IsStreamingServer() {
		return nil, nil, fmt.Errorf("%s/%s is streaming; kind: rpc only supports unary calls", protoService, methodName)
	}
	if _, err := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName()); err != nil {
		return nil, nil, fmt.Errorf("request type %s is not registered: %w", method.Input().FullName(), err)
	}
	if _, err := protoregistry.GlobalTypes.FindMessageByName(method.Output().FullName()); err != nil {
		return nil, nil, fmt.Errorf("response type %s is not registered: %w", method.Output().FullName(), err)
	}
	return conn, method, nil
}

// Aliases lists configured logical service aliases (sorted).
func (c *Catalog) Aliases() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return sortedKeys(c.services)
}

func splitCall(call string) (string, string, error) {
	parts := strings.Split(call, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("upstream.call %q must be <proto service>/<method>, e.g. friends.v1.Friends/ListFriends", call)
	}
	service := strings.TrimSpace(parts[0])
	method := strings.TrimSpace(parts[1])
	if service == "" || method == "" {
		return "", "", fmt.Errorf("upstream.call %q must be <proto service>/<method>", call)
	}
	if !strings.Contains(service, ".") {
		return "", "", fmt.Errorf("upstream.call service %q must be fully qualified (pkg.Service)", service)
	}
	return service, method, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
