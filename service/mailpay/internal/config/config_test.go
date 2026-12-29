package config

import (
	"strings"
	"testing"
)

func envLookup(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func baseEnv() map[string]string {
	return map[string]string{
		EnvDatabaseURL:       "postgres://mailpay:db-secret@postgres:5432/agents?sslmode=disable",
		EnvInternalToken:     "internal-token-secret",
		EnvMailboxGrantToken: "grant-token-secret",
	}
}

func TestLoadDefaultsAndRendersSuccessURL(t *testing.T) {
	cfg, err := Load(envLookup(baseEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8790" || cfg.MailboxURL != "http://mailbox:8091" {
		t.Fatalf("addr/mailbox = %q/%q", cfg.Addr, cfg.MailboxURL)
	}
	if cfg.SuccessURLTemplate != DefaultSuccessTemplate {
		t.Fatalf("success template = %q", cfg.SuccessURLTemplate)
	}
	if cfg.UnitPriceCents != 20 || cfg.MinQuantity != 20 || cfg.MaxQuantity != 10000 || cfg.TermMonths != 12 || cfg.Currency != "USD" {
		t.Fatalf("pricing defaults = %+v", cfg)
	}
	rendered := cfg.RenderSuccessURL("mord_0123456789abcdef0123456789abcdef")
	if rendered != "https://mail.agtim.io/billing/success?order=mord_0123456789abcdef0123456789abcdef" {
		t.Fatalf("rendered success URL = %q", rendered)
	}
	if cfg.Waffo.WebhookEnv != "" || cfg.Waffo.MerchantID != "" {
		t.Fatalf("Waffo must be unconfigured by default: %+v", cfg.Waffo)
	}
	if cfg.Waffo.APIBaseURL != "https://api.waffo.ai" || cfg.Creem.APIBaseURL != "https://api.creem.io" || cfg.Creem.Env != "production" {
		t.Fatalf("provider defaults = %+v / %+v", cfg.Waffo, cfg.Creem)
	}
}

func TestLoadOverridesAndSuccessURLPrecedence(t *testing.T) {
	env := baseEnv()
	env[EnvAddr] = "127.0.0.1:9999"
	env[EnvMailboxURL] = "http://mailbox.internal:8091/"
	env[EnvPublicBaseURL] = "https://mail.example.test/base/"
	env[EnvSuccessURLTemplate] = "https://pay.example.test/done?o={order_id}&x=1"
	env[EnvUnitPriceCents] = "25"
	env[EnvMinQuantity] = "2"
	env[EnvMaxQuantity] = "5"
	env[EnvTermMonths] = "6"
	env[EnvCurrency] = "usd"
	env["WAFFO_MERCHANT_ID"] = "MER_x"
	env["WAFFO_PRIVATE_KEY"] = "line-one\nline-two"
	env["WAFFO_STORE_ID"] = "STO_x"
	env["WAFFO_MAIL_PRODUCT_ID"] = "PROD_x"
	env["WAFFO_WEBHOOK_ENV"] = "PROD"
	env["WAFFO_WEBHOOK_PUBLIC_KEY"] = "PUBLIC_KEY_OVERRIDE"
	env["WAFFO_API_BASE_URL"] = "https://waffo.example.test"
	env["CREEM_API_KEY"] = "creem-key"
	env["CREEM_WEBHOOK_SECRET"] = "creem-secret"
	env["CREEM_MAIL_PRODUCT_ID"] = "prod_x"
	env["CREEM_API_BASE_URL"] = "https://test-api.creem.io"
	env["CREEM_ENV"] = "TEST"
	cfg, err := Load(envLookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9999" || cfg.MailboxURL != "http://mailbox.internal:8091" {
		t.Fatalf("addr/mailbox = %q/%q", cfg.Addr, cfg.MailboxURL)
	}
	if cfg.SuccessURLTemplate != env[EnvSuccessURLTemplate] {
		t.Fatalf("explicit template must win: %q", cfg.SuccessURLTemplate)
	}
	if got := cfg.RenderSuccessURL("mord_x"); got != "https://pay.example.test/done?o=mord_x&x=1" {
		t.Fatalf("rendered success URL = %q", got)
	}
	if cfg.UnitPriceCents != 25 || cfg.MinQuantity != 2 || cfg.MaxQuantity != 5 || cfg.TermMonths != 6 || cfg.Currency != "USD" {
		t.Fatalf("pricing overrides = %+v", cfg)
	}
	if cfg.Waffo.WebhookEnv != "prod" || cfg.Creem.Env != "test" {
		t.Fatalf("provider env = %q / %q", cfg.Waffo.WebhookEnv, cfg.Creem.Env)
	}
	if cfg.Waffo.APIBaseURL != "https://waffo.example.test" || cfg.Creem.APIBaseURL != "https://test-api.creem.io" {
		t.Fatalf("provider bases = %q / %q", cfg.Waffo.APIBaseURL, cfg.Creem.APIBaseURL)
	}
	if cfg.Waffo.PrivateKey != "line-one\nline-two" || cfg.Creem.APIKey != "creem-key" {
		t.Fatal("provider credentials were not loaded intact")
	}
}

func TestLoadDerivesSuccessTemplateFromPublicBase(t *testing.T) {
	env := baseEnv()
	env[EnvPublicBaseURL] = "https://mail.example.test/base/"
	cfg, err := Load(envLookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SuccessURLTemplate != "https://mail.example.test/base/billing/success?order={order_id}" {
		t.Fatalf("template = %q", cfg.SuccessURLTemplate)
	}
	if got := cfg.RenderSuccessURL("mord_1"); got != "https://mail.example.test/base/billing/success?order=mord_1" {
		t.Fatalf("rendered = %q", got)
	}
}

func TestLoadRejectsMissingRequiredWithoutLeakingSecrets(t *testing.T) {
	for _, key := range []string{EnvDatabaseURL, EnvInternalToken, EnvMailboxGrantToken} {
		env := baseEnv()
		delete(env, key)
		_, err := Load(envLookup(env))
		if err == nil {
			t.Fatalf("missing %s must fail", key)
		}
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q must name %s", err.Error(), key)
		}
		for _, secret := range []string{"internal-token-secret", "grant-token-secret", "db-secret"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked %q: %s", secret, err.Error())
			}
		}
	}
}

func TestLoadValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
		want string
	}{
		{"currency must be USD", EnvCurrency, "EUR", EnvCurrency},
		{"unit price not an integer", EnvUnitPriceCents, "abc", EnvUnitPriceCents},
		{"unit price zero", EnvUnitPriceCents, "0", EnvUnitPriceCents},
		{"unit price too large", EnvUnitPriceCents, "10000001", EnvUnitPriceCents},
		{"min quantity zero", EnvMinQuantity, "0", EnvMinQuantity},
		{"max quantity zero", EnvMaxQuantity, "0", EnvMaxQuantity},
		{"max below min", EnvMaxQuantity, "10", EnvMaxQuantity},
		{"term zero", EnvTermMonths, "0", EnvTermMonths},
		{"term too large", EnvTermMonths, "121", EnvTermMonths},
		{"success template without placeholder", EnvSuccessURLTemplate, "https://mail.agtim.io/billing/success", EnvSuccessURLTemplate},
		{"success template with unknown placeholder", EnvSuccessURLTemplate, "https://mail.agtim.io/billing/success?order={order_id}&x={other}", EnvSuccessURLTemplate},
		{"success template plain http", EnvSuccessURLTemplate, "http://mail.agtim.io/billing/success?order={order_id}", EnvSuccessURLTemplate},
		{"public base plain http", EnvPublicBaseURL, "http://mail.agtim.io", EnvPublicBaseURL},
		{"public base with query", EnvPublicBaseURL, "https://mail.agtim.io?x=1", EnvPublicBaseURL},
		{"mailbox url invalid scheme", EnvMailboxURL, "ftp://mailbox:8091", EnvMailboxURL},
		{"mailbox url with credentials", EnvMailboxURL, "http://user:pass@mailbox:8091", EnvMailboxURL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := baseEnv()
			env[tc.key] = tc.val
			_, err := Load(envLookup(env))
			if err == nil {
				t.Fatalf("expected error for %s=%q", tc.key, tc.val)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q must name %s", err.Error(), tc.want)
			}
			for _, secret := range []string{"internal-token-secret", "grant-token-secret", "db-secret"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked %q: %s", secret, err.Error())
				}
			}
		})
	}
}

func TestLoadAllowsLoopbackHTTPForLocalSuccessURLs(t *testing.T) {
	env := baseEnv()
	env[EnvPublicBaseURL] = "http://127.0.0.1:3000"
	cfg, err := Load(envLookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SuccessURLTemplate != "http://127.0.0.1:3000/billing/success?order={order_id}" {
		t.Fatalf("template = %q", cfg.SuccessURLTemplate)
	}
	env = baseEnv()
	env[EnvSuccessURLTemplate] = "http://localhost:3000/done?order={order_id}"
	if _, err := Load(envLookup(env)); err != nil {
		t.Fatalf("localhost template: %v", err)
	}
}
