// Package config holds the stateless MCP gateway configuration.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/zeromicro/go-zero/zrpc"
)

// Config is the YAML config of service/mcp-gateway.
type Config struct {
	Name string
	Host string `json:",default=0.0.0.0"`
	Port int    `json:",default=8090"`

	// PublicURL is the MCP resource origin (RFC 9728 resource / JWT aud).
	PublicURL string
	// IssuerURL is the OAuth authorization server (JWT iss + discovery).
	IssuerURL string

	// MailOnlyHosts is the explicit Host allowlist for the Agent Mail-only MCP
	// surface (issue #751): POST /mcp on these hosts exposes only the mail and
	// read-only mail-billing tools. Any other host (including agtim.io) keeps
	// the full Agents IM + Agent Mail surface. Empty disables mail-only.
	MailOnlyHosts []string `json:",optional"`

	// DataSource is used only for the tools/call audit table and access-token
	// revocation lookups; MCP itself is stateless.
	DataSource string

	// TokenAuth carries the shared HS256 secret used by the OAuth server.
	TokenAuth appconfig.JWTAuthConfig

	// MsgRPC + SocialRPC are the existing domain RPCs the tools map onto.
	MsgRPC      zrpc.RpcClientConf
	SocialRPC   zrpc.RpcClientConf
	IdentityRPC zrpc.RpcClientConf
	// AdminRPC is the feedback data owner (admin-rpc). Optional so the gateway
	// keeps serving existing tools while the config is rolled out; when unset the
	// submit_feedback tool fails closed with an explicit backend error.
	AdminRPC zrpc.RpcClientConf `json:",optional"`
	// ResourceRPC is the media owner (resource-rpc). Optional so the gateway
	// can still serve non-media tools when it is not configured; media tools
	// fail closed with an explicit "media backend is not configured" error.
	ResourceRPC zrpc.RpcClientConf `json:",optional"`

	// Mailbox is the internal mailbox service. It is optional so the MCP
	// gateway can still serve message tools while mail is being rolled out;
	// when BaseURL is set, InternalToken is required.
	Mailbox MailboxConfig `json:",optional"`
	// Mailpay is the internal mailpay HTTP API used only for the safe read-only
	// plans/order-status tools. Optional; when unset those tools fail closed.
	Mailpay MailpayConfig `json:",optional"`

	RateLimit RateLimitConfig `json:",optional"`

	// TokenCache is the process-local TTL cache in front of the oauth_tokens
	// revocation lookup (issue #704 L6). It absorbs PostgreSQL jitter on the
	// MCP hot path; /oauth/revoke takes effect within TTLMillis.
	TokenCache TokenCacheConfig `json:",optional"`

	Log     LogConfig                   `json:",optional"`
	Tracing observability.TracingConfig `json:",optional"`
}

// MailboxConfig configures the internal HTTP mailbox backend.
type MailboxConfig struct {
	BaseURL       string
	InternalToken string `json:",optional"`
	TimeoutMs     int    `json:",default=10000"`
}

// MailpayConfig configures the internal mailpay billing adapter.
type MailpayConfig struct {
	BaseURL       string
	InternalToken string `json:",optional"`
	TimeoutMs     int    `json:",default=10000"`
}

// RateLimitConfig is the per (agent, tool) token bucket.
type RateLimitConfig struct {
	// RPS is the sustained refill rate, Burst the bucket size.
	RPS   float64 `json:",default=5"`
	Burst int     `json:",default=10"`
	// MaxBuckets bounds the in-process bucket map. When exceeded the gateway
	// drops the oldest half instead of growing without bound.
	MaxBuckets int `json:",default=10000"`
}

// TokenCacheConfig bounds the in-process access-token revocation cache.
type TokenCacheConfig struct {
	// Disabled turns the cache off: every request checks PostgreSQL again (the
	// pre-L6 behaviour, also the rollback switch).
	Disabled bool `json:",optional"`
	// TTLMillis is how long a token's revocation state may be reused before the
	// next PostgreSQL lookup. Defaults to 30s.
	TTLMillis int `json:",default=30000"`
	// MaxEntries caps the cache; the least recently used entry is evicted.
	MaxEntries int `json:",default=10000"`
}

// LogConfig keeps the go-zero logger quiet by default.
type LogConfig struct {
	Level string `json:",default=error"`
}

// Normalize fills defaults.
func (c Config) Normalize() Config {
	if strings.TrimSpace(c.Host) == "" {
		c.Host = "0.0.0.0"
	}
	if c.Port <= 0 {
		c.Port = 8090
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = "mcp-gateway"
	}
	c.PublicURL = strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")
	c.IssuerURL = strings.TrimRight(strings.TrimSpace(c.IssuerURL), "/")
	c.MailOnlyHosts = normalizeHostList(c.MailOnlyHosts)
	if c.RateLimit.RPS <= 0 {
		c.RateLimit.RPS = 5
	}
	if c.RateLimit.Burst <= 0 {
		c.RateLimit.Burst = 10
	}
	if c.RateLimit.MaxBuckets <= 0 {
		c.RateLimit.MaxBuckets = 10000
	}
	if c.TokenCache.TTLMillis <= 0 {
		c.TokenCache.TTLMillis = 30000
	}
	if c.TokenCache.MaxEntries <= 0 {
		c.TokenCache.MaxEntries = 10000
	}
	c.Mailbox.BaseURL = strings.TrimRight(strings.TrimSpace(c.Mailbox.BaseURL), "/")
	if c.Mailbox.TimeoutMs <= 0 {
		c.Mailbox.TimeoutMs = 10000
	}
	c.Mailpay.BaseURL = strings.TrimRight(strings.TrimSpace(c.Mailpay.BaseURL), "/")
	if c.Mailpay.TimeoutMs <= 0 {
		c.Mailpay.TimeoutMs = 10000
	}
	return c
}

// Validate rejects unsafe/incomplete configurations.
func (c Config) Validate() error {
	if strings.TrimSpace(c.PublicURL) == "" {
		return errors.New("mcp-gateway: PublicURL is required")
	}
	if strings.TrimSpace(c.IssuerURL) == "" {
		return errors.New("mcp-gateway: IssuerURL is required")
	}
	if strings.TrimSpace(c.DataSource) == "" {
		return errors.New("mcp-gateway: DataSource (DATABASE_URL) is required")
	}
	if strings.TrimSpace(c.TokenAuth.AccessSecret) == "" {
		return errors.New("mcp-gateway: TokenAuth.AccessSecret is required")
	}
	for _, host := range c.MailOnlyHosts {
		if !validMailOnlyHost(host) {
			return fmt.Errorf("mcp-gateway: MailOnlyHosts entry %q must be a bare hostname", host)
		}
	}
	if !hasRPCClientConfig(c.MsgRPC) {
		return errors.New("mcp-gateway: MsgRPC is required")
	}
	if !hasRPCClientConfig(c.SocialRPC) {
		return errors.New("mcp-gateway: SocialRPC is required")
	}
	if !hasRPCClientConfig(c.IdentityRPC) {
		return errors.New("mcp-gateway: IdentityRPC is required")
	}
	if c.Mailbox.BaseURL != "" && strings.TrimSpace(c.Mailbox.InternalToken) == "" {
		return errors.New("mcp-gateway: Mailbox.InternalToken is required when Mailbox.BaseURL is set")
	}
	if c.Mailpay.BaseURL != "" && strings.TrimSpace(c.Mailpay.InternalToken) == "" {
		return errors.New("mcp-gateway: Mailpay.InternalToken is required when Mailpay.BaseURL is set")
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

func normalizeHostList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		host := strings.ToLower(strings.TrimSpace(raw))
		host = strings.TrimSuffix(host, ".")
		if host == "" {
			continue
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	return out
}

func validMailOnlyHost(host string) bool {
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
