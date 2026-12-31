// Package config composes the configuration of the three payment modules in
// the merged payment service.
//
// Secret namespacing is deliberate. The mailpay store, the entitlement
// subscription store and the credit top-up store each have their own Creem
// account / webhook secret. They must never share one bare CREEM_API_KEY,
// because Kubernetes envFrom would silently overwrite one store's secret with
// another's. The merged service therefore reads:
//
//   - mailpay:      MAILPAY_CREEM_* and MAILPAY_WAFFO_* (plus MAILPAY_* pricing)
//   - subscription: SUBSCRIPTION_CREEM_* (plus SUBSCRIPTION_PRODUCT_*)
//   - topup:        bare CREEM_*, WAFFO_*, ALIPAY_* (historic top-up keys)
//
// Missing required keys fail startup and name the environment variable; values
// are never included in errors.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	mailpayconfig "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/config"
	subscriptionconfig "github.com/wujunhui99/agents_im/service/payment/internal/subscription/config"
	topupconfig "github.com/wujunhui99/agents_im/service/payment/internal/topup/config"
)

const (
	DefaultHTTPPort = 8788
	DefaultGRPCPort = 9095
)

// Config is the complete merged payment service configuration.
type Config struct {
	HTTPPort     int
	GRPCPort     int // 0 disables the payment.v1 gRPC listener
	DatabaseURL  string
	Mailpay      mailpayconfig.Config
	Subscription subscriptionconfig.Config
	Topup        topupconfig.Config
}

// Load reads the merged configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom reads the merged configuration from getenv.
func LoadFrom(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	httpPort, err := parsePort("PAYMENT_HTTP_PORT", "PORT", get, DefaultHTTPPort, false)
	if err != nil {
		return Config{}, err
	}
	grpcPort, err := parsePort("PAYMENT_GRPC_PORT", "GRPC_PORT", get, DefaultGRPCPort, true)
	if err != nil {
		return Config{}, err
	}

	databaseURL := get("DATABASE_URL")
	paymentDatabaseURL := get("PAYMENT_DATABASE_URL")
	if databaseURL != "" && paymentDatabaseURL != "" && databaseURL != paymentDatabaseURL {
		return Config{}, fmt.Errorf("DATABASE_URL and PAYMENT_DATABASE_URL are both set but differ; configure one shared database for the merged payment service")
	}
	if databaseURL == "" {
		databaseURL = paymentDatabaseURL
	}
	if databaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required (PAYMENT_DATABASE_URL is accepted as the legacy alias)")
	}

	mailpay, err := mailpayconfig.Load(getenv)
	if err != nil {
		return Config{}, fmt.Errorf("mailpay config: %w", err)
	}
	if !mailpayProviderConfigured(mailpay) {
		return Config{}, fmt.Errorf("mailpay config: no payment provider is fully configured; set MAILPAY_WAFFO_MERCHANT_ID, MAILPAY_WAFFO_PRIVATE_KEY, MAILPAY_WAFFO_STORE_ID, MAILPAY_WAFFO_MAIL_PRODUCT_ID, MAILPAY_WAFFO_WEBHOOK_ENV (prod|test) or MAILPAY_CREEM_API_KEY, MAILPAY_CREEM_WEBHOOK_SECRET, MAILPAY_CREEM_MAIL_PRODUCT_ID")
	}

	subscription, err := subscriptionconfig.Load(getenv)
	if err != nil {
		return Config{}, fmt.Errorf("subscription config: %w", err)
	}

	topup, err := topupconfig.LoadFrom(getenv)
	if err != nil {
		return Config{}, fmt.Errorf("topup config: %w", err)
	}
	if err := topup.Validate(); err != nil {
		return Config{}, fmt.Errorf("topup config: %w", err)
	}
	if !topupProviderConfigured(topup) {
		return Config{}, fmt.Errorf("topup config: no payment provider is configured; set CREEM_API_KEY, WAFFO_MERCHANT_ID plus WAFFO_PRIVATE_KEY plus WAFFO_WEBHOOK_ENV (prod|test), or ALIPAY_APP_ID plus ALIPAY_APP_PRIVATE_KEY plus ALIPAY_PUBLIC_KEY")
	}

	return Config{
		HTTPPort:     httpPort,
		GRPCPort:     grpcPort,
		DatabaseURL:  databaseURL,
		Mailpay:      mailpay,
		Subscription: subscription,
		Topup:        topup,
	}, nil
}

func parsePort(primary, fallback string, get func(string) string, def int, allowZero bool) (int, error) {
	raw := get(primary)
	used := primary
	if raw == "" {
		raw = get(fallback)
		used = fallback
	}
	if raw == "" {
		return def, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || value > 65535 || (!allowZero && value == 0) {
		return 0, fmt.Errorf("%s must be a valid TCP port", used)
	}
	return value, nil
}

func mailpayProviderConfigured(c mailpayconfig.Config) bool {
	waffo := c.Waffo
	waffoComplete := strings.TrimSpace(waffo.MerchantID) != "" &&
		strings.TrimSpace(waffo.PrivateKey) != "" &&
		strings.TrimSpace(waffo.StoreID) != "" &&
		strings.TrimSpace(waffo.ProductID) != "" &&
		(waffo.WebhookEnv == "prod" || waffo.WebhookEnv == "test")
	creem := c.Creem
	creemComplete := strings.TrimSpace(creem.APIKey) != "" &&
		strings.TrimSpace(creem.WebhookSecret) != "" &&
		strings.TrimSpace(creem.ProductID) != ""
	return waffoComplete || creemComplete
}

func topupProviderConfigured(c topupconfig.Config) bool {
	if strings.TrimSpace(c.Creem.APIKey) != "" {
		return true
	}
	waffo := c.Waffo
	if strings.TrimSpace(waffo.MerchantID) != "" && strings.TrimSpace(waffo.PrivateKey) != "" &&
		(waffo.WebhookEnv == "prod" || waffo.WebhookEnv == "test") {
		return true
	}
	alipay := c.Alipay
	return strings.TrimSpace(alipay.AppID) != "" &&
		strings.TrimSpace(alipay.AppPrivateKey) != "" &&
		strings.TrimSpace(alipay.AlipayPublicKey) != ""
}
