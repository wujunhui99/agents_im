// Package config loads the mailpay service configuration from environment
// variables. Secrets are only held in memory and are never rendered by errors
// or logs.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	EnvAddr                = "MAILPAY_ADDR"
	EnvDatabaseURL         = "DATABASE_URL"
	EnvInternalToken       = "MAILPAY_INTERNAL_TOKEN"
	EnvMailboxURL          = "MAILBOX_URL"
	EnvMailboxGrantToken   = "MAILBOX_GRANT_TOKEN"
	EnvPublicBaseURL       = "MAILPAY_PUBLIC_BASE_URL"
	EnvSuccessURLTemplate  = "MAILPAY_SUCCESS_URL_TEMPLATE"
	EnvUnitPriceCents      = "MAILPAY_UNIT_PRICE_CENTS"
	EnvMinQuantity         = "MAILPAY_MIN_QUANTITY"
	EnvMaxQuantity         = "MAILPAY_MAX_QUANTITY"
	EnvTermMonths          = "MAILPAY_TERM_MONTHS"
	EnvCurrency            = "MAILPAY_CURRENCY"
	DefaultAddr            = ":8790"
	DefaultMailboxURL      = "http://mailbox:8091"
	DefaultSuccessTemplate = "https://mail.agtim.io/billing/success?order={order_id}"
	DefaultWaffoAPIBaseURL = "https://api.waffo.ai"
	DefaultCreemAPIBaseURL = "https://api.creem.io"
	DefaultUnitPriceCents  = int64(20)
	DefaultMinQuantity     = 20
	DefaultMaxQuantity     = 10000
	DefaultTermMonths      = 12
	DefaultCurrency        = "USD"
	orderIDPlaceholder     = "{order_id}"
)

// WaffoConfig holds the Waffo credentials and endpoint. Empty values mean the
// provider is not configured; NewWaffo reports which variables are missing.
type WaffoConfig struct {
	MerchantID       string
	PrivateKey       string
	StoreID          string
	ProductID        string
	WebhookEnv       string
	WebhookPublicKey string
	APIBaseURL       string
}

// CreemConfig holds the Creem credentials and endpoint.
type CreemConfig struct {
	APIKey        string
	WebhookSecret string
	ProductID     string
	APIBaseURL    string
	Env           string
}

// Config is the complete mailpay runtime configuration. Secret fields must
// never be logged.
type Config struct {
	Addr               string
	DatabaseURL        string
	InternalToken      string
	MailboxURL         string
	MailboxGrantToken  string
	SuccessURLTemplate string
	UnitPriceCents     int64
	MinQuantity        int
	MaxQuantity        int
	TermMonths         int
	Currency           string
	Waffo              WaffoConfig
	Creem              CreemConfig
}

// Load reads configuration from getenv. Missing required values and invalid
// optional values are startup errors. Errors name the offending environment
// variable but never include its value.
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
		Addr:              withDefault(EnvAddr, DefaultAddr),
		DatabaseURL:       get(EnvDatabaseURL),
		InternalToken:     get(EnvInternalToken),
		MailboxURL:        strings.TrimRight(withDefault(EnvMailboxURL, DefaultMailboxURL), "/"),
		MailboxGrantToken: get(EnvMailboxGrantToken),
		Currency:          strings.ToUpper(withDefault(EnvCurrency, DefaultCurrency)),
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("%s is required", EnvDatabaseURL)
	}
	if c.InternalToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvInternalToken)
	}
	if c.MailboxGrantToken == "" {
		return Config{}, fmt.Errorf("%s is required", EnvMailboxGrantToken)
	}
	if err := validateHTTPURL(c.MailboxURL); err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", EnvMailboxURL, err)
	}

	unitPrice, err := envInt(getenv, EnvUnitPriceCents, DefaultUnitPriceCents, 1, 10_000_000)
	if err != nil {
		return Config{}, err
	}
	minQuantity, err := envInt(getenv, EnvMinQuantity, DefaultMinQuantity, 1, 1_000_000)
	if err != nil {
		return Config{}, err
	}
	maxQuantity, err := envInt(getenv, EnvMaxQuantity, DefaultMaxQuantity, 1, 1_000_000)
	if err != nil {
		return Config{}, err
	}
	termMonths, err := envInt(getenv, EnvTermMonths, DefaultTermMonths, 1, 120)
	if err != nil {
		return Config{}, err
	}
	if maxQuantity < minQuantity {
		return Config{}, fmt.Errorf("%s must be greater than or equal to %s", EnvMaxQuantity, EnvMinQuantity)
	}
	c.UnitPriceCents = unitPrice
	c.MinQuantity = int(minQuantity)
	c.MaxQuantity = int(maxQuantity)
	c.TermMonths = int(termMonths)
	if c.Currency != "USD" {
		return Config{}, fmt.Errorf("%s must be USD", EnvCurrency)
	}

	template := get(EnvSuccessURLTemplate)
	templateSource := EnvSuccessURLTemplate
	if template == "" {
		if base := get(EnvPublicBaseURL); base != "" {
			parsed, err := url.Parse(base)
			if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
				return Config{}, fmt.Errorf("%s must be an absolute URL without query or fragment", EnvPublicBaseURL)
			}
			if err := validateSchemeAndHost(parsed); err != nil {
				return Config{}, fmt.Errorf("%s is invalid: %w", EnvPublicBaseURL, err)
			}
			template = strings.TrimRight(base, "/") + "/billing/success?order=" + orderIDPlaceholder
			templateSource = EnvPublicBaseURL
		} else {
			template = DefaultSuccessTemplate
		}
	}
	if err := validateSuccessTemplate(template); err != nil {
		return Config{}, fmt.Errorf("%s is invalid: %w", templateSource, err)
	}
	c.SuccessURLTemplate = template

	c.Waffo = WaffoConfig{
		MerchantID:       get("WAFFO_MERCHANT_ID"),
		PrivateKey:       get("WAFFO_PRIVATE_KEY"),
		StoreID:          get("WAFFO_STORE_ID"),
		ProductID:        get("WAFFO_MAIL_PRODUCT_ID"),
		WebhookEnv:       strings.ToLower(get("WAFFO_WEBHOOK_ENV")),
		WebhookPublicKey: get("WAFFO_WEBHOOK_PUBLIC_KEY"),
		APIBaseURL:       withDefault("WAFFO_API_BASE_URL", DefaultWaffoAPIBaseURL),
	}
	c.Creem = CreemConfig{
		APIKey:        get("CREEM_API_KEY"),
		WebhookSecret: get("CREEM_WEBHOOK_SECRET"),
		ProductID:     get("CREEM_MAIL_PRODUCT_ID"),
		APIBaseURL:    withDefault("CREEM_API_BASE_URL", DefaultCreemAPIBaseURL),
		Env:           strings.ToLower(withDefault("CREEM_ENV", "production")),
	}
	return c, nil
}

// RenderSuccessURL injects the order id into the configured success URL
// template. The order id is query-escaped defensively.
func (c Config) RenderSuccessURL(orderID string) string {
	return strings.ReplaceAll(c.SuccessURLTemplate, orderIDPlaceholder, url.QueryEscape(orderID))
}

// envInt parses an integer environment variable within [min,max].
func envInt(getenv func(string) string, key string, fallback, min, max int64) (int64, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < min || value > max {
		return 0, fmt.Errorf("%s must be an integer between %d and %d", key, min, max)
	}
	return value, nil
}

// validateHTTPURL accepts an absolute http(s) URL without credentials, query
// or fragment. Internal cluster calls (MAILBOX_URL) may use http.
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

// validateSuccessTemplate requires {order_id}, an absolute https URL (loopback
// http is allowed for local development) and no other template braces.
func validateSuccessTemplate(template string) error {
	if !strings.Contains(template, orderIDPlaceholder) {
		return fmt.Errorf("must contain %s", orderIDPlaceholder)
	}
	rendered := strings.ReplaceAll(template, orderIDPlaceholder, "mord_00000000000000000000000000000000")
	if strings.ContainsAny(rendered, "{}") {
		return errors.New("contains an unsupported template placeholder")
	}
	parsed, err := url.Parse(rendered)
	if err != nil || parsed.Host == "" {
		return errors.New("must be an absolute URL")
	}
	if parsed.User != nil {
		return errors.New("must not contain credentials")
	}
	return validateSchemeAndHost(parsed)
}

func validateSchemeAndHost(parsed *url.URL) error {
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return errors.New("must use https")
	default:
		return errors.New("must use https")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
