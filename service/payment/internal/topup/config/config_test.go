package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfigFile(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func envLookup(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadReadsNonSecretSettingsFromMountedConfigMapFiles(t *testing.T) {
	dir := t.TempDir()
	writeConfigFile(t, dir, "usd_to_cny", "6.70")
	writeConfigFile(t, dir, "points_per_usd", "200")
	writeConfigFile(t, dir, "max_topup_usd", "500")
	writeConfigFile(t, dir, "checkout_expires_seconds", "7200")
	writeConfigFile(t, dir, "creem_product_id", "prod_from_configmap")
	writeConfigFile(t, dir, "waffo_product_id", "PROD_from_configmap")
	writeConfigFile(t, dir, "waffo_webhook_env", "test")
	writeConfigFile(t, dir, "alipay_gateway_url", "https://openapi-sandbox.dl.alipaydev.com/gateway.do")
	writeConfigFile(t, dir, "alipay_notify_url", "https://uat.agtim.xyz/payment-api/api/payments/webhook/alipay")
	writeConfigFile(t, dir, "alipay_return_url", "https://uat.agtim.xyz/me/credit")
	writeConfigFile(t, dir, "alipay_query_interval_seconds", "60")
	env := map[string]string{
		"PAYMENT_ROUTER_CONFIG_DIR": dir,
		// Files must win over any stale credential Secret env.
		"CREEM_PRODUCT_ID": "stale_env_product",
		"USD_TO_CNY":       "999",
	}
	cfg, err := LoadFrom(envLookup(env))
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
	if cfg.Creem.ProductID != "prod_from_configmap" {
		t.Fatalf("creem config = %+v", cfg.Creem)
	}
	if cfg.Waffo.ProductID != "PROD_from_configmap" || cfg.Waffo.WebhookEnv != "test" {
		t.Fatalf("waffo config = %+v", cfg.Waffo)
	}
	if cfg.Alipay.GatewayURL == "" || cfg.Alipay.NotifyURL == "" || cfg.Alipay.ReturnURL == "" {
		t.Fatalf("alipay config = %+v", cfg.Alipay)
	}
	if cfg.CreditGRPCTarget != "127.0.0.1:9095" || cfg.PublicBasePath != "/payment-api" {
		t.Fatalf("credit/base path = %q/%q", cfg.CreditGRPCTarget, cfg.PublicBasePath)
	}
}

func TestLoadDefaultsAndEnvFallbacks(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"PAYMENT_ROUTER_CONFIG_DIR": dir,
	}
	cfg, err := LoadFrom(envLookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.USDToCNY != "6.70" || cfg.PointsPerUSD != 200 || cfg.MaxTopupUSD != 500 || cfg.CheckoutExpiresSeconds != 7200 {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.Waffo.WebhookEnv != "" {
		t.Fatalf("waffo webhook env must not silently default to test: %q", cfg.Waffo.WebhookEnv)
	}
	if cfg.Waffo.ProductID != "" || cfg.Creem.ProductID != "" {
		t.Fatalf("product ids must be explicit, got %+v %+v", cfg.Waffo, cfg.Creem)
	}
	if cfg.Alipay.GatewayURL != "https://openapi-sandbox.dl.alipaydev.com/gateway.do" {
		t.Fatalf("alipay default = %+v", cfg.Alipay)
	}
}

func TestLoadRejectsInvalidIntegerSettings(t *testing.T) {
	dir := t.TempDir()
	writeConfigFile(t, dir, "points_per_usd", "not-an-int")
	_, err := LoadFrom(envLookup(map[string]string{"PAYMENT_ROUTER_CONFIG_DIR": dir}))
	if err == nil || !strings.Contains(err.Error(), "POINTS_PER_USD") {
		t.Fatalf("invalid integer must fail naming the key, got %v", err)
	}
}

func TestValidateRejectsInvalidScalars(t *testing.T) {
	cases := []Config{
		{PointsPerUSD: 0, MaxTopupUSD: 500, CheckoutExpiresSeconds: 7200, CreditGRPCTarget: "x:1"},
		{PointsPerUSD: 200, MaxTopupUSD: 500, CheckoutExpiresSeconds: 0, CreditGRPCTarget: "x:1"},
		{PointsPerUSD: 200, MaxTopupUSD: 0, CheckoutExpiresSeconds: 7200, CreditGRPCTarget: "x:1"},
		{PointsPerUSD: 200, MaxTopupUSD: 500, CheckoutExpiresSeconds: 7200, CreditGRPCTarget: ""},
	}
	for i, c := range cases {
		if err := c.Validate(); err == nil {
			t.Fatalf("case %d should fail validation", i)
		}
	}
}
