package config

import (
	"strings"
	"testing"
)

func envLookup(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func baseEnv(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"DATABASE_URL":                      "postgres://payment:db-secret@postgres:5432/agents?sslmode=disable",
		"MAILPAY_INTERNAL_TOKEN":            "mailpay-token-secret",
		"MAILBOX_GRANT_TOKEN":               "mailbox-grant-secret",
		"MAILPAY_CREEM_API_KEY":             "mailpay-creem-key-secret",
		"MAILPAY_CREEM_WEBHOOK_SECRET":      "mailpay-creem-webhook-secret",
		"MAILPAY_CREEM_MAIL_PRODUCT_ID":     "prod_mailpay",
		"MAILPAY_WAFFO_MERCHANT_ID":         "MER_mailpay",
		"SUBSCRIPTION_INTERNAL_TOKEN":       "subscription-token-secret",
		"SUBSCRIPTION_CREEM_API_KEY":        "subscription-creem-key-secret",
		"SUBSCRIPTION_CREEM_WEBHOOK_SECRET": "subscription-creem-webhook-secret",
		"SUBSCRIPTION_PRODUCT_STARTER":      "prod_starter",
		"SUBSCRIPTION_PRODUCT_PLUS":         "prod_plus",
		"SUBSCRIPTION_PRODUCT_PRO":          "prod_pro",
		"SUBSCRIPTION_PRODUCT_MAX":          "prod_max",
		"IDENTITY_INTERNAL_TOKEN":           "identity-token-secret",
		"PAYMENT_ROUTER_CONFIG_DIR":         t.TempDir(),
		"CREEM_API_KEY":                     "topup-creem-key-secret",
		"CREEM_WEBHOOK_SECRET":              "topup-creem-webhook-secret",
		"CREEM_PRODUCT_ID":                  "prod_topup",
		"WAFFO_MERCHANT_ID":                 "MER_topup",
		"WAFFO_PRIVATE_KEY":                 "topup-waffo-private-key-placeholder",
		"WAFFO_WEBHOOK_ENV":                 "test",
	}
}

func TestLoadKeepsProviderCredentialsNamespacedPerStore(t *testing.T) {
	env := baseEnv(t)
	// Same bare names that used to collide across envFrom Secrets.
	env["WAFFO_STORE_ID"] = "STO_topup"
	env["WAFFO_PRODUCT_ID"] = "PROD_topup"
	env["MAILPAY_WAFFO_WEBHOOK_ENV"] = "prod"
	env["MAILPAY_WAFFO_STORE_ID"] = "STO_mailpay"
	env["MAILPAY_WAFFO_MAIL_PRODUCT_ID"] = "PROD_mailpay"

	cfg, err := LoadFrom(envLookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mailpay.Creem.APIKey != "mailpay-creem-key-secret" ||
		cfg.Mailpay.Creem.WebhookSecret != "mailpay-creem-webhook-secret" ||
		cfg.Mailpay.Creem.ProductID != "prod_mailpay" {
		t.Fatalf("mailpay creem config = %+v", cfg.Mailpay.Creem)
	}
	if cfg.Subscription.Creem.APIKey != "subscription-creem-key-secret" ||
		cfg.Subscription.Creem.WebhookSecret != "subscription-creem-webhook-secret" {
		t.Fatalf("subscription creem config = %+v", cfg.Subscription.Creem)
	}
	if cfg.Topup.Creem.APIKey != "topup-creem-key-secret" ||
		cfg.Topup.Creem.WebhookSecret != "topup-creem-webhook-secret" ||
		cfg.Topup.Creem.ProductID != "prod_topup" {
		t.Fatalf("topup creem config = %+v", cfg.Topup.Creem)
	}
	if cfg.Mailpay.Waffo.MerchantID != "MER_mailpay" || cfg.Mailpay.Waffo.StoreID != "STO_mailpay" ||
		cfg.Mailpay.Waffo.ProductID != "PROD_mailpay" || cfg.Mailpay.Waffo.WebhookEnv != "prod" {
		t.Fatalf("mailpay waffo config = %+v", cfg.Mailpay.Waffo)
	}
	if cfg.Topup.Waffo.MerchantID != "MER_topup" || cfg.Topup.Waffo.StoreID != "STO_topup" ||
		cfg.Topup.Waffo.ProductID != "PROD_topup" || cfg.Topup.Waffo.WebhookEnv != "test" {
		t.Fatalf("topup waffo config = %+v", cfg.Topup.Waffo)
	}
	if cfg.DatabaseURL != env["DATABASE_URL"] {
		t.Fatalf("database url = %q", cfg.DatabaseURL)
	}
	if cfg.HTTPPort != DefaultHTTPPort || cfg.GRPCPort != DefaultGRPCPort {
		t.Fatalf("ports = %d/%d", cfg.HTTPPort, cfg.GRPCPort)
	}
}

func TestLoadFailsWhenMailpayNamespacedKeysAreMissingEvenIfBareKeysExist(t *testing.T) {
	env := baseEnv(t)
	delete(env, "MAILPAY_CREEM_API_KEY")
	delete(env, "MAILPAY_CREEM_WEBHOOK_SECRET")
	delete(env, "MAILPAY_CREEM_MAIL_PRODUCT_ID")
	delete(env, "MAILPAY_WAFFO_MERCHANT_ID")
	// Bare CREEM_*/WAFFO_* belong to the top-up store and must not be reused.
	_, err := LoadFrom(envLookup(env))
	if err == nil {
		t.Fatal("mailpay without namespaced provider keys must fail")
	}
	for _, key := range []string{"MAILPAY_CREEM_API_KEY", "MAILPAY_WAFFO_MERCHANT_ID"} {
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q must name %s", err.Error(), key)
		}
	}
	for _, secret := range []string{"topup-creem-key-secret", "mailpay-token-secret", "mailpay-creem-key-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked %q: %s", secret, err.Error())
		}
	}
}

func TestLoadFailsWhenSubscriptionNamespacedKeysAreMissing(t *testing.T) {
	env := baseEnv(t)
	delete(env, "SUBSCRIPTION_CREEM_API_KEY")
	_, err := LoadFrom(envLookup(env))
	if err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_CREEM_API_KEY") {
		t.Fatalf("missing subscription creem key error = %v", err)
	}
	if strings.Contains(err.Error(), "subscription-creem-key-secret") || strings.Contains(err.Error(), "topup-creem-key-secret") {
		t.Fatalf("error leaked a secret: %s", err.Error())
	}
}

func TestLoadFailsWhenTopupHasNoProvider(t *testing.T) {
	env := baseEnv(t)
	for _, key := range []string{"CREEM_API_KEY", "WAFFO_MERCHANT_ID", "WAFFO_PRIVATE_KEY", "WAFFO_WEBHOOK_ENV"} {
		delete(env, key)
	}
	_, err := LoadFrom(envLookup(env))
	if err == nil || !strings.Contains(err.Error(), "CREEM_API_KEY") {
		t.Fatalf("topup without provider error = %v", err)
	}
}

func TestLoadPortConfiguration(t *testing.T) {
	env := baseEnv(t)
	env["PAYMENT_HTTP_PORT"] = "9000"
	env["PAYMENT_GRPC_PORT"] = "0"
	cfg, err := LoadFrom(envLookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPPort != 9000 || cfg.GRPCPort != 0 {
		t.Fatalf("ports = %d/%d", cfg.HTTPPort, cfg.GRPCPort)
	}
	env["PAYMENT_HTTP_PORT"] = "0"
	if _, err := LoadFrom(envLookup(env)); err == nil {
		t.Fatal("http port 0 must be rejected")
	}
	env["PAYMENT_HTTP_PORT"] = "8788"
	env["PAYMENT_GRPC_PORT"] = "not-a-port"
	if _, err := LoadFrom(envLookup(env)); err == nil || !strings.Contains(err.Error(), "PAYMENT_GRPC_PORT") {
		t.Fatalf("invalid grpc port error = %v", err)
	}
}

func TestLoadDatabaseAliasAndConflict(t *testing.T) {
	env := baseEnv(t)
	delete(env, "DATABASE_URL")
	env["PAYMENT_DATABASE_URL"] = "postgres://legacy:db-secret@postgres:5432/agents"
	cfg, err := LoadFrom(envLookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != env["PAYMENT_DATABASE_URL"] {
		t.Fatalf("database url = %q", cfg.DatabaseURL)
	}
	env["DATABASE_URL"] = "postgres://other:db-secret@postgres:5432/agents"
	if _, err := LoadFrom(envLookup(env)); err == nil || !strings.Contains(err.Error(), "differ") {
		t.Fatalf("conflicting database urls error = %v", err)
	}
}
