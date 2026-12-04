// Package config holds the OAuth 2.1 authorization server configuration.
package config

import (
	"errors"
	"strconv"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
)

// Config is the YAML config of the oauth service (service/identity/oauth).
type Config struct {
	Name string
	Host string `json:",default=0.0.0.0"`
	Port int    `json:",default=8089"`

	// DataSource is the identity database ($DATABASE_URL).
	DataSource string

	// IssuerURL is the authorization server identifier (RFC 8414 `issuer`).
	IssuerURL string
	// ResourceURL is the MCP gateway audience (RFC 9728 `resource`).
	ResourceURL string
	// WebBaseURL is the human-facing web origin that serves /login. When
	// /oauth/authorize has no valid human session cookie it redirects to
	// <WebBaseURL>/login?return_to=<authorize URL>. It must share the web
	// origin with the api-gateway /auth routes so the host-only session cookie
	// is sent back to /oauth/authorize.
	WebBaseURL string

	// AllTokenTTL values are seconds.
	AccessTokenTTL  int64 `json:",default=3600"`
	RefreshTokenTTL int64 `json:",default=2592000"`
	AuthCodeTTL     int64 `json:",default=300"`

	// TokenAuth carries the shared HS256 JWT secret used by login tokens and
	// OAuth access tokens.
	TokenAuth appconfig.JWTAuthConfig

	Log     LogConfig                   `json:",optional"`
	Tracing observability.TracingConfig `json:",optional"`
}

// LogConfig keeps the go-zero logger quiet by default (one line per error).
type LogConfig struct {
	Level string `json:",default=error"`
}

// Normalize fills defaults and trims trailing slashes so the metadata document
// and the issued tokens agree on the issuer/resource values.
func (c Config) Normalize() Config {
	if strings.TrimSpace(c.Host) == "" {
		c.Host = "0.0.0.0"
	}
	if c.Port <= 0 {
		c.Port = 8089
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = "oauth"
	}
	c.IssuerURL = strings.TrimRight(strings.TrimSpace(c.IssuerURL), "/")
	c.ResourceURL = strings.TrimRight(strings.TrimSpace(c.ResourceURL), "/")
	if strings.TrimSpace(c.WebBaseURL) == "" {
		c.WebBaseURL = "https://agtim.xyz"
	}
	c.WebBaseURL = strings.TrimRight(strings.TrimSpace(c.WebBaseURL), "/")
	if c.AccessTokenTTL <= 0 {
		c.AccessTokenTTL = 3600
	}
	if c.RefreshTokenTTL <= 0 {
		c.RefreshTokenTTL = 2592000
	}
	if c.AuthCodeTTL <= 0 {
		c.AuthCodeTTL = 300
	}
	return c
}

// Validate rejects configurations the authorization server cannot serve safely.
func (c Config) Validate() error {
	if strings.TrimSpace(c.DataSource) == "" {
		return errors.New("oauth: DataSource (DATABASE_URL) is required")
	}
	if strings.TrimSpace(c.IssuerURL) == "" {
		return errors.New("oauth: IssuerURL is required")
	}
	if strings.TrimSpace(c.ResourceURL) == "" {
		return errors.New("oauth: ResourceURL is required")
	}
	if strings.TrimSpace(c.TokenAuth.AccessSecret) == "" {
		return errors.New("oauth: TokenAuth.AccessSecret is required")
	}
	return nil
}

// Addr is the listen address.
func (c Config) Addr() string {
	return c.Host + ":" + strconv.Itoa(c.Port)
}
