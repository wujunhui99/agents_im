// Package routes implements the gateway's config-driven HTTP route table.
//
// The table lives in a YAML file (K8s ConfigMap agents-im-routes, mounted at
// /config/routes.yaml) instead of compile-time go-zero handler registration, so
// adding or reshaping an HTTP endpoint no longer needs a gateway build. Two route
// kinds exist:
//
//   - kind: rpc      generic HTTP -> gRPC transcoding (protojson + dynamicpb);
//   - kind: handler  an escape hatch for endpoints whose orchestration cannot be
//     expressed generically; the Go handler name is registered in code and the
//     table only decides whether the route is served, its auth, timeout and rate
//     limit.
//
// A routing configuration is validated before it becomes live. Invalid
// configuration at startup aborts the process (failure first); an invalid hot
// reload keeps the previous valid table and increments
// gateway_config_reload_total{result="failure"}.
package routes

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Version is the only route-table schema version understood by this build.
const Version = 1

const (
	KindRPC     = "rpc"
	KindHandler = "handler"
)

// DefaultTimeout applies when neither defaults.timeout nor the route sets one.
const DefaultTimeout = 5 * time.Second

// MaxTimeout bounds route-level timeouts so a typo cannot pin requests forever.
const MaxTimeout = 60 * time.Second

// Config is the YAML document shape (see deploy/k8s/routes.yaml).
type Config struct {
	Version  int           `yaml:"version"`
	Defaults Defaults      `yaml:"defaults"`
	Routes   []RouteConfig `yaml:"routes"`
}

// Defaults are inherited by every route unless the route overrides them.
type Defaults struct {
	Timeout           *Duration `yaml:"timeout"`
	Auth              AuthSpec  `yaml:"auth"`
	EmitDefaultValues *bool     `yaml:"emit_default_values"`
}

// RouteConfig is one entry of routes[].
type RouteConfig struct {
	ID        string     `yaml:"id"`
	Method    string     `yaml:"method"`
	Path      string     `yaml:"path"`
	Kind      string     `yaml:"kind"`
	Upstream  *Upstream  `yaml:"upstream"`
	Handler   string     `yaml:"handler"`
	Auth      AuthSpec   `yaml:"auth"`
	Timeout   *Duration  `yaml:"timeout"`
	RateLimit *RateLimit `yaml:"rate_limit"`
}

// Upstream identifies the gRPC method a kind: rpc route calls.
type Upstream struct {
	// Service is a logical allowlist alias (identity/social/messages/resource/admin).
	Service string `yaml:"service"`
	// Call is "<proto service>/<method>", e.g. friends.v1.Friends/ListFriends.
	Call string `yaml:"call"`
}

// RateLimit is a token bucket applied per route id.
type RateLimit struct {
	RPS   float64 `yaml:"rps"`
	Burst int     `yaml:"burst"`
}

// AuthSpec accepts either the scalar shorthand used by defaults.auth
// ("required" / "public") or the mapping form used by routes[].auth.
type AuthSpec struct {
	Required *bool    `yaml:"required"`
	Roles    []string `yaml:"roles"`
}

// Duration parses Go duration strings ("5s", "250ms") in YAML.
type Duration time.Duration

func (d Duration) Value() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("duration must be a scalar string, got %s", nodeKind(value))
	}
	raw := strings.TrimSpace(value.Value)
	if raw == "" {
		return fmt.Errorf("duration must not be empty")
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	if parsed <= 0 {
		return fmt.Errorf("duration %q must be positive", raw)
	}
	*d = Duration(parsed)
	return nil
}

func (a *AuthSpec) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(value.Value)) {
		case "", "null":
			return nil
		case "required":
			required := true
			a.Required = &required
			return nil
		case "public", "optional", "none":
			required := false
			a.Required = &required
			return nil
		default:
			return fmt.Errorf("invalid auth value %q: want required or public", value.Value)
		}
	case yaml.MappingNode:
		var raw struct {
			Required *bool    `yaml:"required"`
			Roles    []string `yaml:"roles"`
		}
		if err := value.Decode(&raw); err != nil {
			return err
		}
		a.Required = raw.Required
		a.Roles = raw.Roles
		return nil
	default:
		return fmt.Errorf("auth must be a string or a mapping, got %s", nodeKind(value))
	}
}

// Parse decodes and validates the YAML document shape. Semantic validation
// (handler names, upstream allowlist, path conflicts) lives in validate.go and
// needs the runtime registries.
func Parse(data []byte) (*Config, error) {
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("routes config is empty")
		}
		return nil, fmt.Errorf("decode routes config: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err != nil {
			return nil, fmt.Errorf("decode routes config: %w", err)
		}
		return nil, fmt.Errorf("routes config must contain exactly one YAML document")
	}
	return &cfg, nil
}

// LoadFile reads and parses a route file.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read routes file %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func nodeKind(node *yaml.Node) string {
	switch node.Kind {
	case yaml.ScalarNode:
		return "scalar"
	case yaml.MappingNode:
		return "mapping"
	case yaml.SequenceNode:
		return "sequence"
	default:
		return "node"
	}
}
