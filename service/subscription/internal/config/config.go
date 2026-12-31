// Package config loads the subscription service configuration from environment
// variables. Secrets are held in memory only and are never rendered by errors
// or logs; errors name the offending environment variable and never its value.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/subscription/internal/plans"
)

const (
	EnvAddr                  = "SUBSCRIPTION_ADDR"
	EnvDatabaseURL           = "DATABASE_URL"
	EnvInternalToken         = "SUBSCRIPTION_INTERNAL_TOKEN"
	EnvCreemAPIKey           = "CREEM_API_KEY"
	EnvCreemWebhookSecret    = "CREEM_WEBHOOK_SECRET"
	EnvCreemAPIBaseURL       = "CREEM_API_BASE_URL"
	EnvCreemEnv              = "CREEM_ENV"
	EnvProductStarter        = "SUBSCRIPTION_PRODUCT_STARTER"
	EnvProductPlus           = "SUBSCRIPTION_PRODUCT_PLUS"
	EnvProductPro            = "SUBSCRIPTION_PRODUCT_PRO"
	EnvProductMax            = "SUBSCRIPTION_PRODUCT_MAX"
	EnvPublicBaseURL         = "SUBSCRIPTION_PUBLIC_BASE_URL"
	EnvIdentityInternalURL   = "IDENTITY_INTERNAL_URL"
	EnvIdentityInternalToken = "IDENTITY_INTERNAL_TOKEN"
	EnvMailboxURL            = "MAILBOX_URL"
	EnvMailboxGrantToken     = "MAILBOX_GRANT_TOKEN"
	EnvReconcileInterval     = "SUBSCRIPTION_RECONCILE_INTERVAL"

	DefaultAddr              = ":8792"
	DefaultCreemAPIBaseURL   = "https://api.creem.io"
	DefaultPublicBaseURL     = "https://agtim.io"
	DefaultIdentityURL       = "http://oauth:8089"
	DefaultMailboxURL        = "http://mailbox:8091"
	DefaultReconcileInterval = 60 * time.Second
	SuccessPath              = "/me/subscription?checkout=success"
)

// CreemConfig holds the Creem credentials and endpoint. Secrets are never
// logged.
type CreemConfig struct {
	APIKey        string
	WebhookSecret string
	APIBaseURL    string
	Env           string
}

// Config is the complete subscription runtime configuration.
type Config struct {
	Addr                  string
	DatabaseURL           string
	InternalToken         string
	Creem                 CreemConfig
	Products              map[string]string // plan code -> Creem product id
	PublicBaseURL         string
	SuccessURL            string
	IdentityInternalURL   string
	IdentityInternalToken string
	MailboxURL            string
	MailboxGrantToken     string
	ReconcileInterval     time.Duration
}

// Load reads configuration from getenv. Missing required values and invalid
// optional values are startup errors. Errors name environment variables but
// never include their values.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }
	withDefault := func(key, fallback string) string {
		if value := get(key); value != "" {
			return value
		}
		return fallback
	}

	c := Config{
		Addr:                  withDefault(EnvAddr, DefaultAddr),
		DatabaseURL:           get(EnvDatabaseURL),
		InternalToken:         get(EnvInternalToken),
		IdentityInternalToken: get(EnvIdentityInternalToken),
		MailboxGrantToken:     get(EnvMailboxGrantToken),
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("%s is required", EnvDatabaseURL)
	}
	if c.InternalToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvInternalToken)
	}

	c.Products = make(map[string]string, len(plans.Catalog))
	productEnvs := map[string]string{
		plans.CodeStarter: EnvProductStarter,
		plans.CodePlus:    EnvProductPlus,
		plans.CodePro:     EnvProductPro,
		plans.CodeMax:     EnvProductMax,
	}
	seen := make(map[string]string, len(plans.Catalog))
	for _, plan := range plans.Catalog {
		key := productEnvs[plan.Code]
		value := get(key)
		if value == "" {
			return Config{}, fmt.Errorf("%s is required", key)
		}
		if other, duplicate := seen[value]; duplicate {
			return Config{}, fmt.Errorf("%s must differ from %s", key, other)
		}
		seen[value] = key
		c.Products[plan.Code] = value
	}

	c.Creem = CreemConfig{
		APIKey:        get(EnvCreemAPIKey),
		WebhookSecret: get(EnvCreemWebhookSecret),
		APIBaseURL:    withDefault(EnvCreemAPIBaseURL, DefaultCreemAPIBaseURL),
		Env:           strings.ToLower(withDefault(EnvCreemEnv, "production")),
	}
	if c.Creem.APIKey == "" {
		return Config{}, fmt.Errorf("%s is required", EnvCreemAPIKey)
	}
	if c.Creem.WebhookSecret == "" {
		return Config{}, fmt.Errorf("%s is required", EnvCreemWebhookSecret)
	}
	if c.Creem.Env != "production" && c.Creem.Env != "test" {
		return Config{}, fmt.Errorf("%s must be \"production\" or \"test\"", EnvCreemEnv)
	}
	if _, err := validateEndpoint(c.Creem.APIBaseURL, false); err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", EnvCreemAPIBaseURL, err)
	}

	publicBase := withDefault(EnvPublicBaseURL, DefaultPublicBaseURL)
	parsedBase, err := validateEndpoint(publicBase, true)
	if err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", EnvPublicBaseURL, err)
	}
	c.PublicBaseURL = strings.TrimRight(publicBase, "/")
	if parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
		return Config{}, fmt.Errorf("%s must not contain a query or fragment", EnvPublicBaseURL)
	}
	c.SuccessURL = c.PublicBaseURL + SuccessPath

	c.IdentityInternalURL = strings.TrimRight(withDefault(EnvIdentityInternalURL, DefaultIdentityURL), "/")
	if err := validateHTTPURL(c.IdentityInternalURL); err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", EnvIdentityInternalURL, err)
	}
	if c.IdentityInternalToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvIdentityInternalToken)
	}
	c.MailboxURL = strings.TrimRight(withDefault(EnvMailboxURL, DefaultMailboxURL), "/")
	if err := validateHTTPURL(c.MailboxURL); err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", EnvMailboxURL, err)
	}
	if c.MailboxGrantToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvMailboxGrantToken)
	}

	interval, err := envDuration(getenv, EnvReconcileInterval, DefaultReconcileInterval)
	if err != nil {
		return Config{}, err
	}
	c.ReconcileInterval = interval
	return c, nil
}

// ProductFor returns the configured Creem product id for a plan code.
func (c Config) ProductFor(planCode string) string {
	return c.Products[plans.Normalize(planCode)]
}

// envDuration parses a positive Go duration ("60s") or a bare integer number of
// seconds ("60").
func envDuration(getenv func(string) string, key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback, nil
	}
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if seconds <= 0 || seconds > 86400 {
			return 0, fmt.Errorf("%s must be a positive duration between 1s and 24h", key)
		}
		return time.Duration(seconds) * time.Second, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value < time.Second || value > 24*time.Hour {
		return 0, fmt.Errorf("%s must be a positive duration between 1s and 24h", key)
	}
	return value, nil
}

// validateHTTPURL accepts an absolute http(s) URL without credentials, query
// or fragment. Internal cluster calls may use http.
func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("must be an absolute URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("must use http or https")
	}
	if parsed.User != nil {
		return errors.New("must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("must not contain a query or fragment")
	}
	return nil
}

// validateEndpoint accepts an absolute URL without credentials, query or
// fragment. Creem API base URLs must be https; loopback http is only allowed
// when allowLoopbackHTTP is set.
func validateEndpoint(raw string, allowLoopbackHTTP bool) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return nil, errors.New("must be an absolute URL")
	}
	if parsed.User != nil {
		return nil, errors.New("must not contain credentials")
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		if !allowLoopbackHTTP || !isLoopbackHost(parsed.Hostname()) {
			return nil, errors.New("must use https")
		}
	default:
		return nil, errors.New("must use https")
	}
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
