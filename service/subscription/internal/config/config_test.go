package config

import (
	"strings"
	"testing"
	"time"
)

func envLookup(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func baseEnv() map[string]string {
	return map[string]string{
		EnvDatabaseURL:           "postgres://subscription:db-secret@postgres:5432/agents?sslmode=disable",
		EnvInternalToken:         "internal-token-secret",
		EnvCreemAPIKey:           "creem-api-secret",
		EnvCreemWebhookSecret:    "creem-webhook-secret",
		EnvProductStarter:        "prod_starter",
		EnvProductPlus:           "prod_plus",
		EnvProductPro:            "prod_pro",
		EnvProductMax:            "prod_max",
		EnvIdentityInternalToken: "identity-token-secret",
		EnvMailboxGrantToken:     "mailbox-token-secret",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envLookup(baseEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8792" {
		t.Fatalf("addr = %q", cfg.Addr)
	}
	if cfg.Creem.APIBaseURL != "https://api.creem.io" || cfg.Creem.Env != "production" {
		t.Fatalf("creem defaults = %+v", cfg.Creem)
	}
	if cfg.PublicBaseURL != "https://agtim.io" || cfg.SuccessURL != "https://agtim.io/me/subscription?checkout=success" {
		t.Fatalf("public base/success = %q/%q", cfg.PublicBaseURL, cfg.SuccessURL)
	}
	if cfg.IdentityInternalURL != "http://oauth:8089" || cfg.MailboxURL != "http://mailbox:8091" {
		t.Fatalf("internal urls = %q/%q", cfg.IdentityInternalURL, cfg.MailboxURL)
	}
	if cfg.ReconcileInterval != 60*time.Second {
		t.Fatalf("interval = %v", cfg.ReconcileInterval)
	}
	if cfg.ProductFor("starter") != "prod_starter" || cfg.ProductFor("plus") != "prod_plus" ||
		cfg.ProductFor("pro") != "prod_pro" || cfg.ProductFor("max") != "prod_max" {
		t.Fatalf("products = %+v", cfg.Products)
	}
}

func TestLoadOverrides(t *testing.T) {
	env := baseEnv()
	env[EnvAddr] = "127.0.0.1:9999"
	env[EnvCreemAPIBaseURL] = "https://test-api.creem.io"
	env[EnvCreemEnv] = "TEST"
	env[EnvPublicBaseURL] = "https://staging.agtim.io/"
	env[EnvIdentityInternalURL] = "https://oauth.internal:8089/"
	env[EnvMailboxURL] = "https://mailbox.internal:8091/"
	env[EnvReconcileInterval] = "15s"
	env[EnvProductStarter] = "prod_s2"
	cfg, err := Load(envLookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9999" || cfg.Creem.APIBaseURL != "https://test-api.creem.io" || cfg.Creem.Env != "test" {
		t.Fatalf("overrides = %+v", cfg)
	}
	if cfg.SuccessURL != "https://staging.agtim.io/me/subscription?checkout=success" {
		t.Fatalf("success url = %q", cfg.SuccessURL)
	}
	if cfg.IdentityInternalURL != "https://oauth.internal:8089" || cfg.MailboxURL != "https://mailbox.internal:8091" {
		t.Fatalf("internal urls = %q/%q", cfg.IdentityInternalURL, cfg.MailboxURL)
	}
	if cfg.ReconcileInterval != 15*time.Second {
		t.Fatalf("interval = %v", cfg.ReconcileInterval)
	}
	if cfg.ProductFor("starter") != "prod_s2" {
		t.Fatalf("starter product = %q", cfg.ProductFor("starter"))
	}
	env[EnvReconcileInterval] = "30"
	cfg, err = Load(envLookup(env))
	if err != nil || cfg.ReconcileInterval != 30*time.Second {
		t.Fatalf("bare seconds interval: %v %v", cfg.ReconcileInterval, err)
	}
}

func TestLoadRejectsMissingRequiredWithoutLeakingSecrets(t *testing.T) {
	requiredKeys := []string{
		EnvDatabaseURL, EnvInternalToken, EnvCreemAPIKey, EnvCreemWebhookSecret,
		EnvProductStarter, EnvProductPlus, EnvProductPro, EnvProductMax,
		EnvIdentityInternalToken, EnvMailboxGrantToken,
	}
	secrets := []string{"db-secret", "internal-token-secret", "creem-api-secret", "creem-webhook-secret", "identity-token-secret", "mailbox-token-secret"}
	for _, key := range requiredKeys {
		env := baseEnv()
		delete(env, key)
		_, err := Load(envLookup(env))
		if err == nil {
			t.Fatalf("missing %s must fail", key)
		}
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q must name %s", err.Error(), key)
		}
		for _, secret := range secrets {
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
		{"creem env invalid", EnvCreemEnv, "staging", EnvCreemEnv},
		{"creem base plain http", EnvCreemAPIBaseURL, "http://api.creem.io", EnvCreemAPIBaseURL},
		{"creem base ftp", EnvCreemAPIBaseURL, "ftp://api.creem.io", EnvCreemAPIBaseURL},
		{"creem base loopback http", EnvCreemAPIBaseURL, "http://127.0.0.1:8080", EnvCreemAPIBaseURL},
		{"public base plain http", EnvPublicBaseURL, "http://agtim.io", EnvPublicBaseURL},
		{"public base with query", EnvPublicBaseURL, "https://agtim.io?x=1", EnvPublicBaseURL},
		{"public base with credentials", EnvPublicBaseURL, "https://user:pass@agtim.io", EnvPublicBaseURL},
		{"identity url invalid scheme", EnvIdentityInternalURL, "ftp://oauth:8089", EnvIdentityInternalURL},
		{"identity url credentials", EnvIdentityInternalURL, "http://user:pass@oauth:8089", EnvIdentityInternalURL},
		{"mailbox url query", EnvMailboxURL, "http://mailbox:8091?x=1", EnvMailboxURL},
		{"interval invalid", EnvReconcileInterval, "soon", EnvReconcileInterval},
		{"interval zero", EnvReconcileInterval, "0s", EnvReconcileInterval},
		{"interval too large", EnvReconcileInterval, "48h", EnvReconcileInterval},
		{"duplicate product", EnvProductMax, "prod_starter", EnvProductMax},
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
			for _, secret := range []string{"db-secret", "internal-token-secret", "creem-api-secret", "creem-webhook-secret", "identity-token-secret", "mailbox-token-secret"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked %q: %s", secret, err.Error())
				}
			}
		})
	}
}

func TestLoadAllowsLoopbackHTTPForPublicBase(t *testing.T) {
	env := baseEnv()
	env[EnvPublicBaseURL] = "http://127.0.0.1:3000"
	cfg, err := Load(envLookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SuccessURL != "http://127.0.0.1:3000/me/subscription?checkout=success" {
		t.Fatalf("success url = %q", cfg.SuccessURL)
	}
}
