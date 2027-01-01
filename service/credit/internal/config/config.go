package config

import (
	"errors"
	"os"
	"regexp"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/zeromicro/go-zero/rest"
)

const (
	defaultName = "credit"
	defaultHost = "0.0.0.0"
	defaultPort = 8092
)

// Config is the credit service configuration. It intentionally depends only on
// PostgreSQL: there is no Redis/Kafka wiring and no admin client.
type Config struct {
	rest.RestConf

	// DataSource is the shared PostgreSQL DSN. Tables live in the credit schema.
	DataSource string

	// Schema optionally sets the connection search_path so the unqualified
	// credit table names resolve in the right schema. Empty keeps the role's
	// default (UAT role uses search_path=uat_credit).
	Schema string `json:",optional"`

	// Auth is the shared JWT config used to validate Agent/human tokens issued by
	// auth. Session (jti) revocation is enforced at the edge, not here.
	Auth appconfig.JWTAuthConfig

	// Admin.Token is the service-to-service admin shared secret checked as
	// X-Admin-Token. Empty means admin endpoints fail closed.
	Admin AdminConfig `json:",optional"`

	// Internal.Token is the service-to-service business shared secret checked as
	// X-Internal-Token. Empty means only JWT callers are accepted.
	Internal InternalConfig `json:",optional"`

	// Tracing is optional; zero value keeps tracing disabled.
	Tracing observability.TracingConfig `json:",optional"`
}

// AdminConfig holds the admin shared secret.
type AdminConfig struct {
	Token string `json:",optional"`
}

// InternalConfig holds the internal service shared secret.
type InternalConfig struct {
	Token string `json:",optional"`
}

// Resolve applies defaults and validates required settings.
func (c Config) Resolve() (Config, error) {
	if c.Name == "" {
		c.Name = defaultName
	}
	if c.Host == "" {
		c.Host = defaultHost
	}
	if c.Port == 0 {
		c.Port = defaultPort
	}
	c.DataSource = appconfig.ResolveDataSource(c.DataSource)
	if c.DataSource == "" {
		return c, errors.New("credit: DataSource (DATABASE_URL) is required")
	}
	if strings.TrimSpace(c.Schema) == "" {
		c.Schema = os.Getenv("CREDIT_SCHEMA")
	}
	c.Schema = strings.TrimSpace(c.Schema)
	if c.Schema != "" && !schemaIdentifierPattern.MatchString(c.Schema) {
		return c, errors.New("credit: Schema must be a single SQL identifier")
	}
	// In production an empty JWT secret would make the shared authenticator fall
	// back to the well-known dev secret. Fail closed instead.
	if strings.TrimSpace(c.Auth.AccessSecret) == "" &&
		strings.EqualFold(strings.TrimSpace(os.Getenv("AGENTS_IM_ENV")), "production") {
		return c, errors.New("credit: Auth.AccessSecret (JWT_ACCESS_SECRET) is required in production")
	}
	return c, nil
}

var schemaIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
