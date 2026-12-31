// Package config defines the merged configuration of the auth service
// (service/auth). One process serves both the gRPC face (user.v1.User,
// auth.v1.Auth, agentowners.v1.AgentOwners) and the HTTP face (OAuth 2.1,
// social login, internal entitlements, probes, metrics).
package config

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	oauthconfig "github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/zeromicro/go-zero/zrpc"
)

// Config is the single YAML config of service/auth:
//
//	Name: auth
//	DataSource / TokenAuth / SessionRedis / ResourceRPC / AgentOwnerFreeQuota
//	RPC:  go-zero zrpc.RpcServerConf (ListenOn, Mode, Timeout, Telemetry, ...)
//	HTTP: OAuth issuer/web origins/TTLs + Google/GitHub providers
//
// The shared TokenAuth secret is used by both token managers; the login JWT
// TTL stays TokenAuth.AccessExpire (86400s) while OAuth access tokens keep
// HTTP.AccessTokenTTL (3600s).
type Config struct {
	Name string `json:",default=auth"`

	// DataSource is the identity database shared by both faces.
	DataSource string `json:",optional"`

	// TokenAuth carries the shared HS256 JWT secret and the human login TTL.
	TokenAuth appconfig.JWTAuthConfig

	// SessionRedis stores active human login sessions (jti) and OAuth login
	// transactions / social state.
	SessionRedis appconfig.RedisConfig `json:",optional"`

	// ResourceRPC is the resource-rpc client (avatar media validation in the
	// user domain and verification mail in the auth domain).
	ResourceRPC zrpc.RpcClientConf

	// AgentOwnerFreeQuota is the free owned-Agent limit per human (default 3;
	// AGENT_OWNER_FREE_QUOTA env wins when set).
	AgentOwnerFreeQuota int `json:",optional"`

	// IdentityInternalToken is the bearer secret for the internal entitlement
	// API. Empty means /internal/entitlements/agents fails with 503.
	IdentityInternalToken string `json:",optional"`

	// RPC is the gRPC server section (listen address, mode, telemetry, ...).
	RPC zrpc.RpcServerConf

	// BFF holds the loopback gRPC clients used by the auth/user BFF handlers
	// hosted inside this process. Empty configs default to this process's own
	// gRPC listener on 127.0.0.1:<RPC port> with NonBlock=true (no self-dial
	// deadlock before the gRPC server starts).
	BFF BFFConfig `json:",optional"`

	// HTTP is the HTTP server section (listen address, OAuth issuer, social
	// login providers).
	HTTP HTTPConfig

	Log     oauthconfig.LogConfig       `json:",optional"`
	Tracing observability.TracingConfig `json:",optional"`
}

// BFFConfig carries the RPC client configs for the moved auth and user BFF
// ServiceContexts. Both point at the auth service's own gRPC listener.
type BFFConfig struct {
	AuthRPC zrpc.RpcClientConf `json:",optional"`
	UserRPC zrpc.RpcClientConf `json:",optional"`
}

// HTTPConfig is the nested HTTP section of the merged auth config.
type HTTPConfig struct {
	Host string `json:",default=0.0.0.0"`
	Port int    `json:",default=8089"`

	// IssuerURL is the RFC 8414 issuer identifier; ResourceURL is the RFC 9728
	// MCP gateway audience.
	IssuerURL   string
	ResourceURL string
	// WebBaseURL is the human-facing web origin serving /login and the
	// /c/auth/* SPA pages.
	WebBaseURL string
	// MailWebBaseURL is the optional mail-web origin (https://mail.agtim.io).
	MailWebBaseURL string `json:",optional"`
	// ExtraReturnOrigins lists additional exact http(s) origins accepted for
	// return_to / Origin / Referer validation.
	ExtraReturnOrigins []string `json:",optional"`

	// OAuth token/code TTLs in seconds.
	AccessTokenTTL  int64 `json:",default=3600"`
	RefreshTokenTTL int64 `json:",default=2592000"`
	AuthCodeTTL     int64 `json:",default=300"`

	// Google / GitHub human social login. RedirectURL now points at the SPA
	// completion page (/c/auth/<provider>/complete), not a backend callback.
	Google oauthconfig.GoogleOIDCConfig  `json:",optional"`
	GitHub oauthconfig.GitHubOAuthConfig `json:",optional"`
}

// OAuthConfig projects the shared fields + HTTP section into the OAuth HTTP
// server config consumed by internal/http/server.
func (c Config) OAuthConfig() oauthconfig.Config {
	return oauthconfig.Config{
		Name:                  c.Name,
		Host:                  c.HTTP.Host,
		Port:                  c.HTTP.Port,
		DataSource:            c.DataSource,
		IssuerURL:             c.HTTP.IssuerURL,
		ResourceURL:           c.HTTP.ResourceURL,
		WebBaseURL:            c.HTTP.WebBaseURL,
		MailWebBaseURL:        c.HTTP.MailWebBaseURL,
		ExtraReturnOrigins:    c.HTTP.ExtraReturnOrigins,
		AccessTokenTTL:        c.HTTP.AccessTokenTTL,
		RefreshTokenTTL:       c.HTTP.RefreshTokenTTL,
		AuthCodeTTL:           c.HTTP.AuthCodeTTL,
		AgentOwnerFreeQuota:   c.AgentOwnerFreeQuota,
		IdentityInternalToken: c.IdentityInternalToken,
		TokenAuth:             c.TokenAuth,
		SessionRedis:          c.SessionRedis,
		Google:                c.HTTP.Google,
		GitHub:                c.HTTP.GitHub,
		Log:                   c.Log,
		Tracing:               c.Tracing,
	}
}

// Normalize fills defaults shared by the RPC and HTTP faces.
func (c Config) Normalize() Config {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = "auth"
	}
	if strings.TrimSpace(c.TokenAuth.AccessSecret) == "" {
		c.TokenAuth.AccessSecret = appconfig.DefaultJWTAuthConfig().AccessSecret
	}
	if c.TokenAuth.AccessExpire <= 0 {
		c.TokenAuth.AccessExpire = 86400
	}
	c.IdentityInternalToken = strings.TrimSpace(c.IdentityInternalToken)
	if c.IdentityInternalToken == "" {
		c.IdentityInternalToken = strings.TrimSpace(os.Getenv("IDENTITY_INTERNAL_TOKEN"))
	}

	// Normalize the HTTP face through its own config so every default/trim is
	// shared with the OAuth server.
	oc := c.OAuthConfig().Normalize()
	if oc.Name == "" {
		oc.Name = c.Name
	}
	c.HTTP = HTTPConfig{
		Host:               oc.Host,
		Port:               oc.Port,
		IssuerURL:          oc.IssuerURL,
		ResourceURL:        oc.ResourceURL,
		WebBaseURL:         oc.WebBaseURL,
		MailWebBaseURL:     oc.MailWebBaseURL,
		ExtraReturnOrigins: oc.ExtraReturnOrigins,
		AccessTokenTTL:     oc.AccessTokenTTL,
		RefreshTokenTTL:    oc.RefreshTokenTTL,
		AuthCodeTTL:        oc.AuthCodeTTL,
		Google:             oc.Google,
		GitHub:             oc.GitHub,
	}
	c.AgentOwnerFreeQuota = oc.AgentOwnerFreeQuota

	if strings.TrimSpace(c.RPC.Name) == "" {
		c.RPC.Name = c.Name
	}
	if strings.TrimSpace(c.RPC.ListenOn) == "" {
		c.RPC.ListenOn = "0.0.0.0:9090"
	}
	if strings.TrimSpace(c.RPC.Mode) == "" {
		c.RPC.Mode = "pro"
	}
	if c.RPC.Timeout == 0 {
		c.RPC.Timeout = 2000
	}

	// BFF handlers call this process's own gRPC listener over loopback.
	// Defaulting both clients from RPC.ListenOn keeps deployment configs that
	// predate the BFF section working; NonBlock is forced on so the HTTP
	// handler can be assembled before the gRPC listener is up.
	if !hasRPCClientConfig(c.BFF.AuthRPC) {
		c.BFF.AuthRPC = loopbackRPCClientConf(c.RPC.ListenOn)
	}
	if !hasRPCClientConfig(c.BFF.UserRPC) {
		c.BFF.UserRPC = loopbackRPCClientConf(c.RPC.ListenOn)
	}
	c.BFF.AuthRPC.NonBlock = true
	c.BFF.UserRPC.NonBlock = true
	if c.BFF.AuthRPC.Timeout <= 0 {
		c.BFF.AuthRPC.Timeout = defaultBFFRPCTimeout
	}
	if c.BFF.UserRPC.Timeout <= 0 {
		c.BFF.UserRPC.Timeout = defaultBFFRPCTimeout
	}
	return c
}

// ValidateNormalized rejects configurations that cannot be served safely.
// It is deliberately not named Validate: go-zero calls a Validate method from
// conf.Load before LoadConfig can run Normalize, which would reject valid
// configs that rely on Normalize defaults (for example the BFF loopback
// clients or the default RPC listen address).
func (c Config) ValidateNormalized() error {
	if _, err := appconfig.ResolveAgentOwnerFreeQuota(c.AgentOwnerFreeQuota); err != nil {
		return err
	}
	if strings.TrimSpace(c.DataSource) == "" {
		return errors.New("auth: DataSource (DATABASE_URL) is required")
	}
	if strings.TrimSpace(c.RPC.ListenOn) == "" {
		return errors.New("auth: RPC.ListenOn is required")
	}
	if !hasRPCClientConfig(c.BFF.AuthRPC) || !hasRPCClientConfig(c.BFF.UserRPC) {
		return errors.New("auth: BFF loopback RPC config is required")
	}
	if strings.TrimSpace(c.TokenAuth.AccessSecret) == "" {
		return errors.New("auth: TokenAuth.AccessSecret is required")
	}
	if !hasRPCClientConfig(c.ResourceRPC) {
		return errors.New("auth: ResourceRPC is required")
	}
	if err := c.OAuthConfig().Validate(); err != nil {
		return err
	}
	if c.HTTP.Port <= 0 || c.HTTP.Port > 65535 {
		return errors.New("auth: HTTP.Port must be between 1 and 65535")
	}
	return nil
}

// HTTPAddr is the HTTP listen address.
func (c Config) HTTPAddr() string {
	host := strings.TrimSpace(c.HTTP.Host)
	if host == "" {
		host = "0.0.0.0"
	}
	return host + ":" + strconv.Itoa(c.HTTP.Port)
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}

const defaultBFFRPCTimeout = 5000

// loopbackRPCClientConf points a BFF RPC client at the auth process's own gRPC
// listener. Wildcard listen hosts (0.0.0.0 / ::) become 127.0.0.1; an explicit
// host (for example 127.0.0.1 in tests) is kept.
func loopbackRPCClientConf(listenOn string) zrpc.RpcClientConf {
	return zrpc.RpcClientConf{
		Endpoints: []string{loopbackEndpoint(listenOn)},
		NonBlock:  true,
		Timeout:   defaultBFFRPCTimeout,
	}
}

func loopbackEndpoint(listenOn string) string {
	listenOn = strings.TrimSpace(listenOn)
	host, port, err := net.SplitHostPort(listenOn)
	if err != nil || port == "" {
		return listenOn
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
