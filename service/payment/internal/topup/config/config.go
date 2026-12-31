// Package config loads the top-up module configuration from environment
// variables and the mounted router ConfigMap directory.
//
// Routing (provider/strategy) is refreshed on every checkout by the router; the
// remaining non-secret settings are read once at startup. Values the ConfigMap
// provides (usd_to_cny, points_per_usd, product IDs, ...) can be supplied either
// as files in the ConfigMap directory or as environment variables. Files win so
// a stale credential Secret cannot override the ConfigMap's non-secret product
// IDs.
//
// Provider credentials for the top-up store deliberately keep the historic
// bare CREEM_* / WAFFO_* / ALIPAY_* names (the ingress payment store owns those
// keys in the merged deployment). The mailpay and subscription modules use
// suffixed names (MAILPAY_CREEM_*, SUBSCRIPTION_CREEM_*), so a single
// envFrom no longer lets one store's CREEM_API_KEY overwrite another's.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultCheckoutExpiresSeconds = 7200
	DefaultMaxTopUpUSD            = 500
	DefaultPointsPerUSD           = 200
	DefaultUSDToCNY               = "6.70"
)

// Config is the top-up module configuration.
type Config struct {
	ConfigDir              string
	CORSOrigins            []string
	SuccessURLUAT          string
	SuccessURLProd         string
	CheckoutExpiresSeconds int
	MaxTopupUSD            int64
	PointsPerUSD           int64
	USDToCNY               string

	CreditGRPCTarget    string
	CreditInternalToken string
	AlipayQueryInterval time.Duration
	PublicBasePath      string

	Waffo  WaffoConfig
	Creem  CreemConfig
	Alipay AlipayConfig
}

type WaffoConfig struct {
	MerchantID       string
	PrivateKey       string
	StoreID          string
	ProductID        string
	WebhookEnv       string
	WebhookPublicKey string
	BaseURL          string
}

type CreemConfig struct {
	APIKey        string
	WebhookSecret string
	ProductID     string
	APIBaseURL    string
}

type AlipayConfig struct {
	AppID           string
	SellerID        string
	SellerEmail     string
	AppPrivateKey   string
	AlipayPublicKey string
	GatewayURL      string
	NotifyURL       string
	ReturnURL       string
	Subject         string
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom reads configuration from getenv. Tests inject a map-backed lookup.
// Missing optional settings get the documented defaults; invalid values fail
// explicitly (no silent fallback). Provider credentials remain lazy so one
// unconfigured provider never takes the whole process down; startup and
// readiness fail visibly when no provider is usable.
func LoadFrom(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }
	dir := firstNonEmpty(get("PAYMENT_ROUTER_CONFIG_DIR"), get("PAYMENT_CONFIG_DIR"))
	if dir == "" {
		dir = "/config/payment-router"
	}
	checkoutExpires, err := fileInt(getenv, dir, "checkout_expires_seconds", "CHECKOUT_EXPIRES_SECONDS", DefaultCheckoutExpiresSeconds)
	if err != nil {
		return Config{}, err
	}
	maxTopup, err := fileInt(getenv, dir, "max_topup_usd", "MAX_TOPUP_USD", DefaultMaxTopUpUSD)
	if err != nil {
		return Config{}, err
	}
	points, err := fileInt(getenv, dir, "points_per_usd", "POINTS_PER_USD", DefaultPointsPerUSD)
	if err != nil {
		return Config{}, err
	}
	alipayInterval, err := fileInt(getenv, dir, "alipay_query_interval_seconds", "ALIPAY_QUERY_INTERVAL_SECONDS", 0)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		ConfigDir:              dir,
		CORSOrigins:            splitCSV(envValue(getenv, "CORS_ORIGIN", "http://localhost:5173")),
		SuccessURLUAT:          envValue(getenv, "SUCCESS_URL_UAT", "https://uat.agtim.xyz/me/credit"),
		SuccessURLProd:         envValue(getenv, "SUCCESS_URL_PROD", "https://agtim.xyz/me/credit"),
		CheckoutExpiresSeconds: int(checkoutExpires),
		MaxTopupUSD:            maxTopup,
		PointsPerUSD:           points,
		USDToCNY:               fileValue(getenv, dir, "usd_to_cny", "USD_TO_CNY", DefaultUSDToCNY),
		CreditGRPCTarget:       envValue(getenv, "PAYMENT_CREDIT_GRPC_TARGET", "127.0.0.1:9095"),
		CreditInternalToken:    get("CREDIT_INTERNAL_TOKEN"),
		AlipayQueryInterval:    time.Duration(alipayInterval) * time.Second,
		PublicBasePath:         envValue(getenv, "PAYMENT_PUBLIC_BASE_PATH", "/payment-api"),
	}
	cfg.Waffo = WaffoConfig{
		MerchantID:       get("WAFFO_MERCHANT_ID"),
		PrivateKey:       get("WAFFO_PRIVATE_KEY"),
		StoreID:          fileValue(getenv, dir, "waffo_store_id", "WAFFO_STORE_ID", ""),
		ProductID:        fileValue(getenv, dir, "waffo_product_id", "WAFFO_PRODUCT_ID", ""),
		WebhookEnv:       strings.ToLower(fileValue(getenv, dir, "waffo_webhook_env", "WAFFO_WEBHOOK_ENV", "")),
		WebhookPublicKey: get("WAFFO_WEBHOOK_PUBLIC_KEY"),
		BaseURL:          envValue(getenv, "WAFFO_API_BASE_URL", "https://api.waffo.ai"),
	}
	cfg.Creem = CreemConfig{
		APIKey:        get("CREEM_API_KEY"),
		WebhookSecret: get("CREEM_WEBHOOK_SECRET"),
		ProductID:     fileValue(getenv, dir, "creem_product_id", "CREEM_PRODUCT_ID", ""),
		APIBaseURL:    fileValue(getenv, dir, "creem_api_base_url", "CREEM_API_BASE_URL", "https://test-api.creem.io"),
	}
	cfg.Alipay = AlipayConfig{
		AppID:           fileValue(getenv, dir, "alipay_app_id", "ALIPAY_APP_ID", ""),
		SellerID:        fileValue(getenv, dir, "alipay_seller_id", "ALIPAY_SELLER_ID", ""),
		SellerEmail:     fileValue(getenv, dir, "alipay_seller_email", "ALIPAY_SELLER_EMAIL", ""),
		AppPrivateKey:   get("ALIPAY_APP_PRIVATE_KEY"),
		AlipayPublicKey: get("ALIPAY_PUBLIC_KEY"),
		GatewayURL:      fileValue(getenv, dir, "alipay_gateway_url", "ALIPAY_GATEWAY_URL", "https://openapi-sandbox.dl.alipaydev.com/gateway.do"),
		NotifyURL:       fileValue(getenv, dir, "alipay_notify_url", "ALIPAY_NOTIFY_URL", ""),
		ReturnURL:       fileValue(getenv, dir, "alipay_return_url", "ALIPAY_RETURN_URL", "https://uat.agtim.xyz/me/credit"),
		Subject:         fileValue(getenv, dir, "alipay_subject", "ALIPAY_SUBJECT", "Agents IM credits"),
	}
	if cfg.Waffo.BaseURL == "" {
		cfg.Waffo.BaseURL = "https://api.waffo.ai"
	}
	if cfg.Creem.APIBaseURL == "" {
		cfg.Creem.APIBaseURL = "https://test-api.creem.io"
	}
	if cfg.Alipay.Subject == "" {
		cfg.Alipay.Subject = "Agents IM credits"
	}
	if cfg.Waffo.WebhookPublicKey == "" {
		if cfg.Waffo.WebhookEnv == "prod" {
			cfg.Waffo.WebhookPublicKey = get("WAFFO_WEBHOOK_PROD_PUBLIC_KEY")
		} else if cfg.Waffo.WebhookEnv == "test" {
			cfg.Waffo.WebhookPublicKey = get("WAFFO_WEBHOOK_TEST_PUBLIC_KEY")
		}
	}
	if cfg.PublicBasePath == "" {
		cfg.PublicBasePath = "/payment-api"
	}
	return cfg, nil
}

// Validate checks the scalar settings that must be valid for the top-up module
// to serve checkout.
func (c Config) Validate() error {
	if c.PointsPerUSD <= 0 || c.PointsPerUSD > 1_000_000 {
		return fmt.Errorf("payment: points_per_usd must be in [1,1000000]")
	}
	if c.MaxTopupUSD <= 0 || c.MaxTopupUSD > 1_000_000 {
		return fmt.Errorf("payment: max_topup_usd must be in (0,1000000]")
	}
	if c.CheckoutExpiresSeconds <= 0 {
		return fmt.Errorf("payment: checkout_expires_seconds must be positive")
	}
	if strings.TrimSpace(c.CreditGRPCTarget) == "" {
		return fmt.Errorf("payment: PAYMENT_CREDIT_GRPC_TARGET must not be empty")
	}
	return nil
}

func envValue(getenv func(string) string, name, fallback string) string {
	if value := strings.TrimSpace(getenv(name)); value != "" {
		return value
	}
	return fallback
}

// fileValue reads <dir>/<key> first, then the named env var, then the fallback.
func fileValue(getenv func(string) string, dir, key, envName, fallback string) string {
	if raw, err := os.ReadFile(filepath.Join(dir, key)); err == nil {
		if value := strings.TrimSpace(string(raw)); value != "" {
			return value
		}
	}
	if value := strings.TrimSpace(getenv(envName)); value != "" {
		return value
	}
	return fallback
}

// fileInt reads an integer setting from the ConfigMap file, env var or
// fallback. A present but non-integer value is an explicit error.
func fileInt(getenv func(string) string, dir, key, envName string, fallback int64) (int64, error) {
	text := fileValue(getenv, dir, key, envName, "")
	if text == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("payment: %s must be an integer", strings.ToUpper(key))
	}
	return parsed, nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
