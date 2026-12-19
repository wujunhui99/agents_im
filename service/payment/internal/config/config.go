// Package config loads the payment service configuration from environment
// variables and the mounted router ConfigMap directory.
//
// Routing (provider/strategy) is refreshed on every checkout by the router; the
// remaining non-secret settings are read once at startup. Values the UAT
// ConfigMap provides (usd_to_cny, points_per_usd, product IDs, ...) can be
// supplied either as files in the ConfigMap directory or as environment
// variables. Files win so a stale credential Secret cannot override the
// ConfigMap's non-secret product IDs.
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
	DefaultHTTPPort               = 8788
	DefaultGRPCPort               = 9095
	DefaultCheckoutExpiresSeconds = 7200
	DefaultMaxTopUpUSD            = 500
	DefaultPointsPerUSD           = 200
	DefaultUSDToCNY               = "6.70"
)

// Config is the process-level payment configuration.
type Config struct {
	HTTPPort               int
	GRPCPort               int
	DatabaseURL            string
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
	StarterProductID string
	ProProductID     string
	WebhookEnv       string
	WebhookPublicKey string
	BaseURL          string
}

type CreemConfig struct {
	APIKey           string
	WebhookSecret    string
	ProductID        string
	StarterProductID string
	ProProductID     string
	APIBaseURL       string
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

// Load reads configuration from the environment and the optional ConfigMap
// directory. Missing optional settings get the documented defaults; missing
// required settings are reported by BuildValidation or by the provider
// constructors (so one unconfigured provider never takes the process down).
func Load() (Config, error) {
	dir := firstNonEmpty(os.Getenv("PAYMENT_ROUTER_CONFIG_DIR"), os.Getenv("PAYMENT_CONFIG_DIR"))
	if dir == "" {
		dir = "/config/payment-router"
	}
	cfg := Config{
		HTTPPort:               envInt("PORT", DefaultHTTPPort),
		GRPCPort:               envInt("GRPC_PORT", DefaultGRPCPort),
		ConfigDir:              dir,
		CORSOrigins:            splitCSV(envValue("CORS_ORIGIN", "http://localhost:5173")),
		SuccessURLUAT:          envValue("SUCCESS_URL_UAT", "https://uat.agtim.xyz/me/credit"),
		SuccessURLProd:         envValue("SUCCESS_URL_PROD", "https://agtim.xyz/me/credit"),
		CheckoutExpiresSeconds: int(fileInt("checkout_expires_seconds", "CHECKOUT_EXPIRES_SECONDS", DefaultCheckoutExpiresSeconds)),
		MaxTopupUSD:            fileInt("max_topup_usd", "MAX_TOPUP_USD", DefaultMaxTopUpUSD),
		PointsPerUSD:           fileInt("points_per_usd", "POINTS_PER_USD", DefaultPointsPerUSD),
		USDToCNY:               fileValue("usd_to_cny", "USD_TO_CNY", DefaultUSDToCNY),
		CreditGRPCTarget:       envValue("PAYMENT_CREDIT_GRPC_TARGET", "127.0.0.1:9095"),
		CreditInternalToken:    os.Getenv("CREDIT_INTERNAL_TOKEN"),
		AlipayQueryInterval:    time.Duration(fileInt("alipay_query_interval_seconds", "ALIPAY_QUERY_INTERVAL_SECONDS", 0)) * time.Second,
		PublicBasePath:         envValue("PAYMENT_PUBLIC_BASE_PATH", "/payment-api"),
	}
	cfg.DatabaseURL = firstNonEmpty(os.Getenv("PAYMENT_DATABASE_URL"), os.Getenv("DATABASE_URL"))
	cfg.Waffo = WaffoConfig{
		MerchantID:       os.Getenv("WAFFO_MERCHANT_ID"),
		PrivateKey:       os.Getenv("WAFFO_PRIVATE_KEY"),
		StoreID:          fileValue("waffo_store_id", "WAFFO_STORE_ID", ""),
		ProductID:        fileValue("waffo_product_id", "WAFFO_PRODUCT_ID", "PROD_25HcDbzbecEpeF9vAC8aaU"),
		StarterProductID: fileValue("waffo_subscription_starter_id", "WAFFO_SUBSCRIPTION_STARTER_ID", "PROD_5suiuBQBrDV9c2GV2AkCAs"),
		ProProductID:     fileValue("waffo_subscription_pro_id", "WAFFO_SUBSCRIPTION_PRO_ID", "PROD_3LC05KYOjPZfAf52av9Q0a"),
		WebhookEnv:       fileValue("waffo_webhook_env", "WAFFO_WEBHOOK_ENV", "test"),
		WebhookPublicKey: os.Getenv("WAFFO_WEBHOOK_PUBLIC_KEY"),
		BaseURL:          envValue("WAFFO_API_BASE_URL", "https://api.waffo.ai"),
	}
	cfg.Creem = CreemConfig{
		APIKey:           os.Getenv("CREEM_API_KEY"),
		WebhookSecret:    os.Getenv("CREEM_WEBHOOK_SECRET"),
		ProductID:        fileValue("creem_product_id", "CREEM_PRODUCT_ID", ""),
		StarterProductID: fileValue("creem_subscription_starter_id", "CREEM_SUBSCRIPTION_STARTER_ID", ""),
		ProProductID:     fileValue("creem_subscription_pro_id", "CREEM_SUBSCRIPTION_PRO_ID", ""),
		APIBaseURL:       fileValue("creem_api_base_url", "CREEM_API_BASE_URL", "https://test-api.creem.io"),
	}
	cfg.Alipay = AlipayConfig{
		AppID:           fileValue("alipay_app_id", "ALIPAY_APP_ID", ""),
		SellerID:        fileValue("alipay_seller_id", "ALIPAY_SELLER_ID", ""),
		SellerEmail:     fileValue("alipay_seller_email", "ALIPAY_SELLER_EMAIL", ""),
		AppPrivateKey:   os.Getenv("ALIPAY_APP_PRIVATE_KEY"),
		AlipayPublicKey: os.Getenv("ALIPAY_PUBLIC_KEY"),
		GatewayURL:      fileValue("alipay_gateway_url", "ALIPAY_GATEWAY_URL", "https://openapi-sandbox.dl.alipaydev.com/gateway.do"),
		NotifyURL:       fileValue("alipay_notify_url", "ALIPAY_NOTIFY_URL", ""),
		ReturnURL:       fileValue("alipay_return_url", "ALIPAY_RETURN_URL", "https://uat.agtim.xyz/me/credit"),
		Subject:         fileValue("alipay_subject", "ALIPAY_SUBJECT", "Agents IM credits"),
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
	cfg.Waffo.WebhookEnv = strings.ToLower(strings.TrimSpace(cfg.Waffo.WebhookEnv))
	if cfg.Waffo.WebhookEnv != "prod" {
		cfg.Waffo.WebhookEnv = "test"
	}
	if cfg.Waffo.WebhookPublicKey == "" {
		// Match the SDK's env-specific key resolution (test or prod).
		if cfg.Waffo.WebhookEnv == "prod" {
			cfg.Waffo.WebhookPublicKey = os.Getenv("WAFFO_WEBHOOK_PROD_PUBLIC_KEY")
		} else {
			cfg.Waffo.WebhookPublicKey = os.Getenv("WAFFO_WEBHOOK_TEST_PUBLIC_KEY")
		}
	}
	return cfg, nil
}

// Validate checks the scalar settings that must be valid for the process to
// serve checkout. Provider credentials remain lazy (missing credentials only
// make that provider unavailable).
func (c Config) Validate() error {
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("payment: PAYMENT_DATABASE_URL or DATABASE_URL is required")
	}
	if c.PointsPerUSD <= 0 || c.PointsPerUSD > 1_000_000 {
		return fmt.Errorf("payment: points_per_usd must be in [1,1000000]")
	}
	if c.MaxTopupUSD <= 0 || c.MaxTopupUSD > 1_000_000 {
		return fmt.Errorf("payment: max_topup_usd must be in (0,1000000]")
	}
	if c.CheckoutExpiresSeconds <= 0 {
		return fmt.Errorf("payment: checkout_expires_seconds must be positive")
	}
	if c.HTTPPort <= 0 || c.GRPCPort < 0 {
		return fmt.Errorf("payment: invalid port configuration")
	}
	return nil
}

func envValue(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envInt(name string, fallback int) int {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}

// fileValue reads <ConfigDir>/<key> first, then the named env var, then the
// fallback. Missing or unreadable files are treated as absent (the router
// itself fails loudly when its provider/strategy files are malformed).
func fileValue(key, envName, fallback string) string {
	if raw, err := os.ReadFile(filepath.Join(configDir(), key)); err == nil {
		if value := strings.TrimSpace(string(raw)); value != "" {
			return value
		}
	}
	if value := strings.TrimSpace(os.Getenv(envName)); value != "" {
		return value
	}
	return fallback
}

func configDir() string {
	if dir := firstNonEmpty(os.Getenv("PAYMENT_ROUTER_CONFIG_DIR"), os.Getenv("PAYMENT_CONFIG_DIR")); dir != "" {
		return dir
	}
	return "/config/payment-router"
}

func fileInt(key, envName string, fallback int64) int64 {
	text := fileValue(key, envName, "")
	if text == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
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
