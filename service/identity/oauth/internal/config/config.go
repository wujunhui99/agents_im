// Package config holds the OAuth 2.1 authorization server configuration.
package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/zeromicro/go-zero/zrpc"
)

// DefaultGoogleRedirectURL is the browser callback registered in Google Console.
const DefaultGoogleRedirectURL = "https://agtim.io/auth/google/callback"

// DefaultGitHubRedirectURL is the browser callback registered in the GitHub
// OAuth App.
const DefaultGitHubRedirectURL = "https://agtim.io/auth/github/callback"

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

	// MailWebBaseURL is the mail-web origin (https://mail.agtim.io). A social
	// login started from mail.agtim.io passes return_to=<this origin>/; the
	// callback sends the one-time login code back to that origin's complete page.
	// Empty disables mail-web returns (host-only deployments, UAT).
	MailWebBaseURL string `json:",optional"`

	// ExtraReturnOrigins lists additional exact http(s) origins accepted for the
	// OAuth return_to parameter. WebBaseURL, MailWebBaseURL and the configured
	// CompleteURL origins are always accepted; this is for local dev hosts.
	ExtraReturnOrigins []string `json:",optional"`

	// AllTokenTTL values are seconds.
	AccessTokenTTL  int64 `json:",default=3600"`
	RefreshTokenTTL int64 `json:",default=2592000"`
	AuthCodeTTL     int64 `json:",default=300"`
	// AgentOwnerFreeQuota is the maximum number of free owned Agent identities
	// per human owner (default 3; AGENT_OWNER_FREE_QUOTA env wins when set).
	AgentOwnerFreeQuota int `json:",optional"`

	// IdentityInternalToken is the bearer secret for the internal identity
	// entitlement API (POST/GET /internal/entitlements/agents). It is distinct
	// from the JWT signing secret and reads from IDENTITY_INTERNAL_TOKEN when
	// not set explicitly. Empty means the internal endpoints fail with 503.
	IdentityInternalToken string `json:",optional"`

	// TokenAuth carries the shared HS256 JWT secret used by login tokens and
	// OAuth access tokens. AccessExpire is the human login-token TTL.
	TokenAuth appconfig.JWTAuthConfig

	// SessionRedis stores active login sessions (jti). Google login issues a
	// normal human JWT, so the gateway/msg-gateway session check must see it.
	SessionRedis appconfig.RedisConfig `json:",optional"`

	// UserRPC is the identity-rpc user.v1.User client used to find/create human
	// accounts and load their profile for the login response. Only required when
	// Google login is configured.
	UserRPC zrpc.RpcClientConf `json:",optional"`

	// Google enables human "Continue with Google". When ClientID/ClientSecret
	// are empty the /auth/google/* endpoints answer 503 and password login is
	// unaffected.
	Google GoogleOIDCConfig `json:",optional"`

	// GitHub enables human "Continue with GitHub". When ClientID/ClientSecret
	// are empty the /auth/github/* endpoints answer 503 and password login is
	// unaffected.
	GitHub GitHubOAuthConfig `json:",optional"`

	Log     LogConfig                   `json:",optional"`
	Tracing observability.TracingConfig `json:",optional"`
}

// GoogleOIDCConfig is the Google OIDC relying-party configuration.
type GoogleOIDCConfig struct {
	ClientID     string `json:",optional"`
	ClientSecret string `json:",optional"`
	// RedirectURL must exactly match an Authorized redirect URI in Google
	// Console (https://agtim.io/auth/google/callback by default).
	RedirectURL string `json:",optional"`
	// Issuer is the OIDC discovery base; testing points this at httptest.
	Issuer string `json:",optional"`
	// CompleteURL is the SPA page the callback redirects to. Empty derives
	// <redirect-origin>/auth/google/complete.
	CompleteURL string `json:",optional"`
}

// Enabled reports whether Google login has the minimum credentials.
func (g GoogleOIDCConfig) Enabled() bool {
	return strings.TrimSpace(g.ClientID) != "" && strings.TrimSpace(g.ClientSecret) != ""
}

// GitHubOAuthConfig is the GitHub OAuth 2.0 relying-party configuration.
// GitHub has no OIDC discovery document, so only the browser callback and the
// SPA completion page are configurable.
type GitHubOAuthConfig struct {
	ClientID     string `json:",optional"`
	ClientSecret string `json:",optional"`
	// RedirectURL must exactly match the callback URL registered in the GitHub
	// OAuth App (https://agtim.io/auth/github/callback by default).
	RedirectURL string `json:",optional"`
	// CompleteURL is the SPA page the callback redirects to. Empty derives
	// <redirect-origin>/auth/github/complete.
	CompleteURL string `json:",optional"`
}

// Enabled reports whether GitHub login has the minimum credentials.
func (g GitHubOAuthConfig) Enabled() bool {
	return strings.TrimSpace(g.ClientID) != "" && strings.TrimSpace(g.ClientSecret) != ""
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
		c.WebBaseURL = "https://agtim.io"
	}
	c.WebBaseURL = strings.TrimRight(strings.TrimSpace(c.WebBaseURL), "/")
	c.MailWebBaseURL = strings.TrimRight(strings.TrimSpace(c.MailWebBaseURL), "/")
	for i, origin := range c.ExtraReturnOrigins {
		c.ExtraReturnOrigins[i] = strings.TrimRight(strings.TrimSpace(origin), "/")
	}
	if c.AccessTokenTTL <= 0 {
		c.AccessTokenTTL = 3600
	}
	if c.RefreshTokenTTL <= 0 {
		c.RefreshTokenTTL = 2592000
	}
	if c.AuthCodeTTL <= 0 {
		c.AuthCodeTTL = 300
	}
	if quota, err := appconfig.ResolveAgentOwnerFreeQuota(c.AgentOwnerFreeQuota); err == nil {
		c.AgentOwnerFreeQuota = quota
	} else {
		// Validate reports the invalid env value at startup.
		c.AgentOwnerFreeQuota = 0
	}
	c.IdentityInternalToken = strings.TrimSpace(c.IdentityInternalToken)
	if c.IdentityInternalToken == "" {
		c.IdentityInternalToken = strings.TrimSpace(os.Getenv("IDENTITY_INTERNAL_TOKEN"))
	}
	c.Google = c.Google.normalize()
	c.GitHub = c.GitHub.normalize()
	return c
}

func (g GoogleOIDCConfig) normalize() GoogleOIDCConfig {
	g.ClientID = strings.TrimSpace(g.ClientID)
	g.ClientSecret = strings.TrimSpace(g.ClientSecret)
	g.RedirectURL = strings.TrimSpace(g.RedirectURL)
	if g.RedirectURL == "" {
		g.RedirectURL = DefaultGoogleRedirectURL
	}
	g.Issuer = strings.TrimRight(strings.TrimSpace(g.Issuer), "/")
	if g.Issuer == "" {
		g.Issuer = "https://accounts.google.com"
	}
	g.CompleteURL = strings.TrimSpace(g.CompleteURL)
	if g.CompleteURL == "" {
		if parsed, err := url.Parse(g.RedirectURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			g.CompleteURL = parsed.Scheme + "://" + parsed.Host + "/auth/google/complete"
		}
	}
	return g
}

func (g GitHubOAuthConfig) normalize() GitHubOAuthConfig {
	g.ClientID = strings.TrimSpace(g.ClientID)
	g.ClientSecret = strings.TrimSpace(g.ClientSecret)
	g.RedirectURL = strings.TrimSpace(g.RedirectURL)
	if g.RedirectURL == "" {
		g.RedirectURL = DefaultGitHubRedirectURL
	}
	g.CompleteURL = strings.TrimSpace(g.CompleteURL)
	if g.CompleteURL == "" {
		if parsed, err := url.Parse(g.RedirectURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			g.CompleteURL = parsed.Scheme + "://" + parsed.Host + "/auth/github/complete"
		}
	}
	return g
}

// Validate rejects configurations the authorization server cannot serve safely.
func (c Config) Validate() error {
	if _, err := appconfig.ResolveAgentOwnerFreeQuota(c.AgentOwnerFreeQuota); err != nil {
		return err
	}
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
	if c.Google.Enabled() {
		if err := validateSocialProvider("Google", c.Google.RedirectURL, c.Google.CompleteURL); err != nil {
			return err
		}
	}
	if c.GitHub.Enabled() {
		if err := validateSocialProvider("GitHub", c.GitHub.RedirectURL, c.GitHub.CompleteURL); err != nil {
			return err
		}
	}
	if c.MailWebBaseURL != "" {
		if err := validateOriginURL("MailWebBaseURL", c.MailWebBaseURL); err != nil {
			return err
		}
	}
	for _, origin := range c.ExtraReturnOrigins {
		if err := validateOriginURL("ExtraReturnOrigins", origin); err != nil {
			return err
		}
	}
	if c.Google.Enabled() || c.GitHub.Enabled() {
		// Both login flows resolve accounts through identity-rpc and record the
		// active session in Redis.
		if !hasRPCClientConfig(c.UserRPC) {
			return errors.New("oauth: UserRPC is required when social login is enabled")
		}
		if strings.TrimSpace(c.SessionRedis.Addr) == "" {
			return errors.New("oauth: SessionRedis.Addr is required when social login is enabled")
		}
	}
	return nil
}

func validateSocialProvider(name, redirectURL, completeURL string) error {
	if strings.TrimSpace(redirectURL) == "" {
		return errors.New("oauth: " + name + ".RedirectURL is required when " + name + " login is enabled")
	}
	complete, err := url.Parse(completeURL)
	if err != nil || !complete.IsAbs() {
		return errors.New("oauth: " + name + ".CompleteURL must be an absolute URL")
	}
	return nil
}

func validateOriginURL(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return errors.New("oauth: " + name + " must be an absolute origin")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return errors.New("oauth: " + name + " must use http or https")
	}
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("oauth: " + name + " must be an origin without path, query or fragment")
	}
	return nil
}

// Addr is the listen address.
func (c Config) Addr() string {
	return c.Host + ":" + strconv.Itoa(c.Port)
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
