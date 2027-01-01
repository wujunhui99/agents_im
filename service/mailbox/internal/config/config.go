// Package config loads the mailbox service configuration from environment
// variables. The service has no config file: this keeps the small deployment
// surface limited to explicit process environment.
package config

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	EnvAddr           = "MAILBOX_ADDR"
	EnvDatabaseURL    = "DATABASE_URL"
	EnvDomain         = "MAILBOX_DOMAIN"
	EnvAllowedDomains = "MAILBOX_ALLOWED_DOMAINS"
	EnvDefaultDomain  = "MAILBOX_DEFAULT_DOMAIN"
	EnvFreeQuota      = "MAILBOX_FREE_QUOTA"
	EnvInternalToken  = "MAILBOX_INTERNAL_TOKEN"
	EnvInboundSecret  = "MAILBOX_INBOUND_SECRET"
	EnvGrantToken     = "MAILBOX_GRANT_TOKEN"
	EnvMaxRawBytes    = "MAILBOX_MAX_RAW_BYTES"
	EnvIdentityRPC    = "IDENTITY_RPC_ENDPOINT"
	EnvSocialRPC      = "SOCIAL_RPC_ENDPOINT"
	DefaultAddr       = ":8091"
	DefaultDomain     = "agtim.xyz"
	// DefaultIdentityRPC and DefaultSocialRPC match the local dev
	// service ports; deployments should set the explicit env vars.
	DefaultIdentityRPC = "127.0.0.1:9090"
	DefaultSocialRPC   = "127.0.0.1:9092"
	// DefaultFreeQuota is the legacy per-Agent free mailbox base for
	// ownerless/standalone Agents. Human-owned mailboxes use the fixed
	// user-level pool rules (at most 3 free mailboxes total per human owner,
	// at most one per free suffix, no per-owned-Agent free limit; issue #740).
	DefaultFreeQuota   = 3
	DefaultMaxRawBytes = int64(10 << 20) // 10 MiB
)

// Config is the complete runtime configuration. Secret values are intentionally
// never rendered by Error or logged by this package.
type Config struct {
	Addr           string
	DatabaseURL    string
	Domain         string
	AllowedDomains []string
	DefaultDomain  string
	FreeQuota      int
	InternalToken  string
	InboundSecret  string
	GrantToken     string
	MaxRawBytes    int64
	// IdentityRPCEndpoint and SocialRPCEndpoint back the human BFF routes
	// under /c/mailbox (auth user/agent-owners and social
	// organizations membership).
	IdentityRPCEndpoint string
	SocialRPCEndpoint   string
}

// Load reads configuration from getenv. Empty optional values receive their
// documented defaults; missing required values are a startup error.
//
// Errors only name the offending environment variable; they never include its
// value because several of these variables are secrets.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	c := Config{
		Addr:                get(EnvAddr),
		DatabaseURL:         get(EnvDatabaseURL),
		Domain:              get(EnvDomain),
		InternalToken:       get(EnvInternalToken),
		InboundSecret:       get(EnvInboundSecret),
		GrantToken:          get(EnvGrantToken),
		IdentityRPCEndpoint: get(EnvIdentityRPC),
		SocialRPCEndpoint:   get(EnvSocialRPC),
	}
	if c.Addr == "" {
		c.Addr = DefaultAddr
	}
	if c.Domain == "" {
		c.Domain = DefaultDomain
	} else {
		c.Domain = normalizeDomain(c.Domain)
	}
	if c.IdentityRPCEndpoint == "" {
		c.IdentityRPCEndpoint = DefaultIdentityRPC
	}
	if c.SocialRPCEndpoint == "" {
		c.SocialRPCEndpoint = DefaultSocialRPC
	}

	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("%s is required", EnvDatabaseURL)
	}
	if c.InternalToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvInternalToken)
	}
	if c.InboundSecret == "" {
		return Config{}, fmt.Errorf("%s is required", EnvInboundSecret)
	}
	if c.GrantToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvGrantToken)
	}
	if c.GrantToken == c.InternalToken {
		return Config{}, fmt.Errorf("%s must be a distinct secret from %s", EnvGrantToken, EnvInternalToken)
	}
	if err := validateDomain(c.Domain); err != nil {
		return Config{}, fmt.Errorf("%s: %w", EnvDomain, err)
	}

	// Allowed claim domains. When unset, only the legacy MAILBOX_DOMAIN is
	// allowed. Domains are lowercased, trimmed of one trailing root dot and
	// validated; duplicates are removed while preserving order.
	allowedRaw := get(EnvAllowedDomains)
	if allowedRaw == "" {
		c.AllowedDomains = []string{c.Domain}
	} else {
		seen := make(map[string]struct{})
		for _, raw := range strings.Split(allowedRaw, ",") {
			domain := normalizeDomain(raw)
			if domain == "" {
				// Tolerate trailing commas and empty CSV segments.
				continue
			}
			if err := validateDomain(domain); err != nil {
				return Config{}, fmt.Errorf("%s: %w", EnvAllowedDomains, err)
			}
			if _, duplicate := seen[domain]; duplicate {
				continue
			}
			seen[domain] = struct{}{}
			c.AllowedDomains = append(c.AllowedDomains, domain)
		}
		if len(c.AllowedDomains) == 0 {
			return Config{}, fmt.Errorf("%s must contain at least one domain", EnvAllowedDomains)
		}
	}

	// Default claim domain: MAILBOX_DEFAULT_DOMAIN when set, otherwise the
	// legacy MAILBOX_DOMAIN. It must be one of the allowed claim domains.
	c.DefaultDomain = c.Domain
	if defaultRaw := get(EnvDefaultDomain); defaultRaw != "" {
		c.DefaultDomain = normalizeDomain(defaultRaw)
		if err := validateDomain(c.DefaultDomain); err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvDefaultDomain, err)
		}
	}
	if !containsDomain(c.AllowedDomains, c.DefaultDomain) {
		return Config{}, fmt.Errorf("%s must be one of %s", EnvDefaultDomain, EnvAllowedDomains)
	}

	freeQuotaRaw := get(EnvFreeQuota)
	if freeQuotaRaw == "" {
		c.FreeQuota = DefaultFreeQuota
	} else {
		n, err := strconv.Atoi(freeQuotaRaw)
		if err != nil || n <= 0 || n > math.MaxInt32 {
			return Config{}, fmt.Errorf("%s must be a positive integer", EnvFreeQuota)
		}
		c.FreeQuota = n
	}

	rawMax := get(EnvMaxRawBytes)
	if rawMax == "" {
		c.MaxRawBytes = DefaultMaxRawBytes
	} else {
		n, err := strconv.ParseInt(rawMax, 10, 64)
		if err != nil || n <= 0 || n > math.MaxInt32 {
			return Config{}, fmt.Errorf("%s must be an integer between 1 and %d", EnvMaxRawBytes, math.MaxInt32)
		}
		c.MaxRawBytes = n
	}
	return c, nil
}

// NormalizeDomain canonicalises a configured mailbox domain. It is exported so
// the service can apply the same normalization when constructed directly in
// tests or other composition roots.
func NormalizeDomain(domain string) string {
	return normalizeDomain(domain)
}

func normalizeDomain(domain string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
}

func containsDomain(domains []string, want string) bool {
	for _, domain := range domains {
		if domain == want {
			return true
		}
	}
	return false
}

func validateDomain(domain string) error {
	if domain == "" {
		return errors.New("domain must not be empty")
	}
	if len(domain) > 253 {
		return errors.New("domain is too long")
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" {
			return errors.New("domain contains an empty label")
		}
		if len(label) > 63 {
			return errors.New("domain label is too long")
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return fmt.Errorf("domain contains invalid character %q", ch)
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("domain label must not start or end with '-'")
		}
	}
	return nil
}
