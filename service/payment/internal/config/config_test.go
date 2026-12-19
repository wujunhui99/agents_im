package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfigFile(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadReadsNonSecretSettingsFromMountedConfigMapFiles(t *testing.T) {
	dir := t.TempDir()
	writeConfigFile(t, dir, "usd_to_cny", "6.70")
	writeConfigFile(t, dir, "points_per_usd", "200")
	writeConfigFile(t, dir, "max_topup_usd", "500")
	writeConfigFile(t, dir, "checkout_expires_seconds", "7200")
	writeConfigFile(t, dir, "creem_product_id", "prod_from_configmap")
	writeConfigFile(t, dir, "creem_subscription_starter_id", "prod_starter_configmap")
	writeConfigFile(t, dir, "creem_subscription_pro_id", "prod_pro_configmap")
	writeConfigFile(t, dir, "waffo_product_id", "PROD_from_configmap")
	writeConfigFile(t, dir, "waffo_subscription_starter_id", "PROD_starter_configmap")
	writeConfigFile(t, dir, "waffo_subscription_pro_id", "PROD_pro_configmap")
	writeConfigFile(t, dir, "waffo_webhook_env", "test")
	writeConfigFile(t, dir, "alipay_gateway_url", "https://openapi-sandbox.dl.alipaydev.com/gateway.do")
	writeConfigFile(t, dir, "alipay_notify_url", "https://uat.agtim.xyz/payment-api/api/payments/webhook/alipay")
	writeConfigFile(t, dir, "alipay_return_url", "https://uat.agtim.xyz/me/credit")
	writeConfigFile(t, dir, "alipay_query_interval_seconds", "60")
	t.Setenv("PAYMENT_ROUTER_CONFIG_DIR", dir)
	t.Setenv("PAYMENT_DATABASE_URL", "postgres://uat.invalid/agents_im?sslmode=disable")
	t.Setenv("PORT", "8788")
	t.Setenv("GRPC_PORT", "9095")
	// Files must win over any stale credential Secret env (the old nodes set
	// CREEM_PRODUCT_ID etc. via env).
	t.Setenv("CREEM_PRODUCT_ID", "stale_env_product")
	t.Setenv("USD_TO_CNY", "999")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.USDToCNY != "6.70" || cfg.PointsPerUSD != 200 || cfg.MaxTopupUSD != 500 ||
		cfg.CheckoutExpiresSeconds != 7200 || cfg.AlipayQueryInterval != 60*time.Second {
		t.Fatalf("pricing config = %+v", cfg)
	}
	if cfg.Creem.ProductID != "prod_from_configmap" || cfg.Creem.StarterProductID != "prod_starter_configmap" ||
		cfg.Creem.ProProductID != "prod_pro_configmap" {
		t.Fatalf("creem config = %+v", cfg.Creem)
	}
	if cfg.Waffo.ProductID != "PROD_from_configmap" || cfg.Waffo.StarterProductID != "PROD_starter_configmap" ||
		cfg.Waffo.ProProductID != "PROD_pro_configmap" || cfg.Waffo.WebhookEnv != "test" {
		t.Fatalf("waffo config = %+v", cfg.Waffo)
	}
	if cfg.Alipay.GatewayURL == "" || cfg.Alipay.NotifyURL == "" || cfg.Alipay.ReturnURL == "" {
		t.Fatalf("alipay config = %+v", cfg.Alipay)
	}
	if cfg.HTTPPort != 8788 || cfg.GRPCPort != 9095 {
		t.Fatalf("ports = %d/%d", cfg.HTTPPort, cfg.GRPCPort)
	}
}

func TestLoadDefaultsAndEnvFallbacks(t *testing.T) {
	t.Setenv("PAYMENT_ROUTER_CONFIG_DIR", t.TempDir())
	t.Setenv("PAYMENT_DATABASE_URL", "postgres://uat.invalid/agents_im")
	for _, key := range []string{"USD_TO_CNY", "POINTS_PER_USD", "MAX_TOPUP_USD", "CHECKOUT_EXPIRES_SECONDS", "ALIPAY_QUERY_INTERVAL_SECONDS", "PORT", "GRPC_PORT"} {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.USDToCNY != "6.70" || cfg.PointsPerUSD != 200 || cfg.MaxTopupUSD != 500 ||
		cfg.CheckoutExpiresSeconds != 7200 || cfg.HTTPPort != 8788 || cfg.GRPCPort != 9095 {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.Waffo.WebhookEnv != "test" || cfg.Alipay.GatewayURL != "https://openapi-sandbox.dl.alipaydev.com/gateway.do" {
		t.Fatalf("provider defaults = %+v %+v", cfg.Waffo, cfg.Alipay)
	}
}
