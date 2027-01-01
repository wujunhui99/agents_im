// Package config holds the OAuth 2.1 authorization server / HTTP auth config.
package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
)

// DefaultGoogleRedirectURL is the SPA completion page registered as an
// Authorized redirect URI in Google Console. The web frontend receives the
// provider code there and POSTs it to /c/auth/google/exchange.
const DefaultGoogleRedirectURL = "https://agtim.io/c/auth/google/complete"

// DefaultGitHubRedirectURL is the SPA completion page registered as the GitHub
// OAuth App Authorization callback URL.
const DefaultGitHubRedirectURL = "https://agtim.io/c/auth/github/complete"

// Config is the HTTP/OAuth section config of the auth service.
type Config struct {
	Name string
	Host string `json:",default=0.0.0.0"`
	Port int    `json:",default=8089"`

	// DataSource is the identity database ($DATABASE_URL).
	DataSource string

	// IssuerURL is the authorization server identifier (RFC 8414 issuer).
	IssuerURL string
	// ResourceURL is the MCP gateway audience (RFC 9728 resource).
	ResourceURL string
	// WebBaseURL is the human-facing web origin that serves /login and the
	// /c/auth/* SPA pages. It must share the web origin with the api-gateway
	// /auth routes so the host-only session cookie is sent back to authorize.
	WebBaseURL string

	// MailWebBaseURL is the mail-web origin (https://mail.agtim.io). A social
	// login started from mail.agtim.io passes return_to=<this origin>/; return
	// origins must be allowlisted. Empty disables mail-web returns.
	MailWebBaseURL string `json:",optional"`

	// MailOnlyResourceHosts is the allowlist of bare hostnames whose /mcp is the
	// Agent Mail-only MCP surface (issue #830). An OAuth authorize request whose
	// `resource` points at one of these hosts uses the human account flow and
	// never provisions an Agent. OAUTH_MAIL_ONLY_RESOURCE_HOSTS (comma-separated)
	// overrides the default when set.
	MailOnlyResourceHosts []string `json:",optional"`

	// ExtraReturnOrigins lists additional exact http(s) origins accepted for
	// return_to / Origin / Referer validation. WebBaseURL, MailWebBaseURL and
	// the configured CompleteURL/RedirectURL origins are always accepted.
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

	// SessionRedis stores active login sessions (jti) and one-time social
	// login transactions.
	SessionRedis appconfig.RedisConfig `json:",optional"`

	// Google enables human "Continue with Google". When ClientID/ClientSecret
	// are empty the /c/auth/google/* endpoints answer 503 and password login is
	// unaffected.
	Google GoogleOIDCConfig `json:",optional"`

	// GitHub enables human "Continue with GitHub". When ClientID/ClientSecret
	// are empty the /c/auth/github/* endpoints answer 503 and password login is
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
	// Console. It points at the SPA completion page
	// (https://agtim.io/c/auth/google/complete by default).
	RedirectURL string `json:",optional"`
	// Issuer is the OIDC discovery base; testing points this at httptest.
	Issuer string `json:",optional"`
	// CompleteURL is the SPA completion page (used for return-origin
	// allowlisting). Empty derives <redirect-origin>/c/auth/google/complete.
	CompleteURL string `json:",optional"`
}

// Enabled reports whether Google login has the minimum credentials.
func (g GoogleOIDCConfig) Enabled() bool {
	return strings.TrimSpace(g.ClientID) != "" && strings.TrimSpace(g.ClientSecret) != ""
}

// GitHubOAuthConfig is the GitHub OAuth 2.0 relying-party configuration.
type GitHubOAuthConfig struct {
	ClientID     string `json:",optional"`
	ClientSecret string `json:",optional"`
	// RedirectURL must exactly match the callback URL registered in the GitHub
	// OAuth App. It points at the SPA completion page
	// (https://agtim.io/c/auth/github/complete by default).
	RedirectURL string `json:",optional"`
	// CompleteURL is the SPA completion page (used for return-origin
	// allowlisting). Empty derives <redirect-origin>/c/auth/github/complete.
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
		c.Name = "auth"
	}
	c.IssuerURL = strings.TrimRight(strings.TrimSpace(c.IssuerURL), "/")
	c.ResourceURL = strings.TrimRight(strings.TrimSpace(c.ResourceURL), "/")
	if strings.TrimSpace(c.WebBaseURL) == "" {
		c.WebBaseURL = "https://agtim.io"
	}
	c.WebBaseURL = strings.TrimRight(strings.TrimSpace(c.WebBaseURL), "/")
	c.MailWebBaseURL = strings.TrimRight(strings.TrimSpace(c.MailWebBaseURL), "/")
	if envHosts := os.Getenv("OAUTH_MAIL_ONLY_RESOURCE_HOSTS"); strings.TrimSpace(envHosts) != "" {
		if normalized := normalizeMailOnlyResourceHosts(strings.Split(envHosts, ",")); len(normalized) > 0 {
			c.MailOnlyResourceHosts = normalized
		}
	}
	c.MailOnlyResourceHosts = normalizeMailOnlyResourceHosts(c.MailOnlyResourceHosts)
	if len(c.MailOnlyResourceHosts) == 0 {
		c.MailOnlyResourceHosts = []string{"mail.agtim.io"}
	}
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
			g.CompleteURL = parsed.Scheme + "://" + parsed.Host + "/c/auth/google/complete"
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
			g.CompleteURL = parsed.Scheme + "://" + parsed.Host + "/c/auth/github/complete"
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
		return errors.New("auth: DataSource (DATABASE_URL) is required")
	}
	if strings.TrimSpace(c.IssuerURL) == "" {
		return errors.New("auth: IssuerURL is required")
	}
	if strings.TrimSpace(c.ResourceURL) == "" {
		return errors.New("auth: ResourceURL is required")
	}
	if strings.TrimSpace(c.TokenAuth.AccessSecret) == "" {
		return errors.New("auth: TokenAuth.AccessSecret is required")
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
	for _, host := range c.MailOnlyResourceHosts {
		if !validResourceHostname(host) {
			return errors.New("auth: MailOnlyResourceHosts entries must be bare hostnames")
		}
	}
	for _, origin := range c.ExtraReturnOrigins {
		if err := validateOriginURL("ExtraReturnOrigins", origin); err != nil {
			return err
		}
	}
	if c.Google.Enabled() || c.GitHub.Enabled() {
		// Social login records the active session and one-time transaction in
		// Redis. Account lookup/creation is in-process (internal/rpc/user), so
		// no UserRPC client config is required.
		if strings.TrimSpace(c.SessionRedis.Addr) == "" {
			return errors.New("auth: SessionRedis.Addr is required when social login is enabled")
		}
	}
	return nil
}

// MailOnlyHost reports whether host (a Host header or bare hostname) is one of
// the configured mail-only MCP resource hosts.
func (c Config) MailOnlyHost(host string) bool {
	normalized := normalizeResourceHost(host)
	if normalized == "" {
		return false
	}
	for _, candidate := range c.MailOnlyResourceHosts {
		if normalized == candidate {
			return true
		}
	}
	return false
}

// MailOnlyResource reports whether raw looks like a URI whose host is a
// configured mail-only MCP resource host.
func (c Config) MailOnlyResource(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return false
	}
	return c.MailOnlyHost(parsed.Hostname())
}

func normalizeMailOnlyResourceHosts(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		host := normalizeResourceHost(raw)
		if host == "" {
			continue
		}
		if _, dup := seen[host]; dup {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	return out
}

func normalizeResourceHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return strings.TrimSuffix(host, ".")
}

func validResourceHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func validateSocialProvider(name, redirectURL, completeURL string) error {
	if strings.TrimSpace(redirectURL) == "" {
		return errors.New("auth: " + name + ".RedirectURL is required when " + name + " login is enabled")
	}
	if parsed, err := url.Parse(redirectURL); err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return errors.New("auth: " + name + ".RedirectURL must be an absolute URL")
	}
	complete, err := url.Parse(completeURL)
	if err != nil || !complete.IsAbs() {
		return errors.New("auth: " + name + ".CompleteURL must be an absolute URL")
	}
	return nil
}

func validateOriginURL(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return errors.New("auth: " + name + " must be an absolute origin")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return errors.New("auth: " + name + " must use http or https")
	}
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("auth: " + name + " must be an origin without path, query or fragment")
	}
	return nil
}

// Addr is the HTTPS listen address.
func (c Config) Addr() string {
	return c.Host + ":" + strconv.Itoa(c.Port)
}
