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
	EnvAddr            = "MAILBOX_ADDR"
	EnvDatabaseURL     = "DATABASE_URL"
	EnvDomain          = "MAILBOX_DOMAIN"
	EnvInternalToken   = "MAILBOX_INTERNAL_TOKEN"
	EnvInboundSecret   = "MAILBOX_INBOUND_SECRET"
	EnvMaxRawBytes     = "MAILBOX_MAX_RAW_BYTES"
	DefaultAddr        = ":8091"
	DefaultDomain      = "agtim.xyz"
	DefaultMaxRawBytes = int64(10 << 20) // 10 MiB
)

// Config is the complete runtime configuration. Secret values are intentionally
// never rendered by Error or logged by this package.
type Config struct {
	Addr          string
	DatabaseURL   string
	Domain        string
	InternalToken string
	InboundSecret string
	MaxRawBytes   int64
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
		Addr:          get(EnvAddr),
		DatabaseURL:   get(EnvDatabaseURL),
		Domain:        get(EnvDomain),
		InternalToken: get(EnvInternalToken),
		InboundSecret: get(EnvInboundSecret),
	}
	if c.Addr == "" {
		c.Addr = DefaultAddr
	}
	if c.Domain == "" {
		c.Domain = DefaultDomain
	} else {
		c.Domain = normalizeDomain(c.Domain)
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
	if err := validateDomain(c.Domain); err != nil {
		return Config{}, fmt.Errorf("%s: %w", EnvDomain, err)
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
