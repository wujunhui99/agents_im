package config

import (
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func validEnv() map[string]string {
	return map[string]string{
		EnvDatabaseURL:   "postgres://mailbox-test:fake@localhost:5432/mailbox_test?sslmode=disable",
		EnvInternalToken: "test-internal-token",
		EnvInboundSecret: "test-inbound-secret",
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Addr != DefaultAddr {
		t.Errorf("Addr = %q, want %q", c.Addr, DefaultAddr)
	}
	if c.Domain != DefaultDomain {
		t.Errorf("Domain = %q, want %q", c.Domain, DefaultDomain)
	}
	if c.MaxRawBytes != DefaultMaxRawBytes {
		t.Errorf("MaxRawBytes = %d, want %d", c.MaxRawBytes, DefaultMaxRawBytes)
	}
}

func TestLoadOverridesAndNormalizes(t *testing.T) {
	values := validEnv()
	values[EnvAddr] = "127.0.0.1:18091"
	values[EnvDomain] = "  Example.TEST. "
	values[EnvMaxRawBytes] = "2048"
	c, err := Load(env(values))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Addr != "127.0.0.1:18091" {
		t.Errorf("Addr = %q", c.Addr)
	}
	if c.Domain != "example.test" {
		t.Errorf("Domain = %q, want example.test", c.Domain)
	}
	if c.MaxRawBytes != 2048 {
		t.Errorf("MaxRawBytes = %d, want 2048", c.MaxRawBytes)
	}
}

func TestLoadRequiresSecretEnvironment(t *testing.T) {
	for _, key := range []string{EnvDatabaseURL, EnvInternalToken, EnvInboundSecret} {
		values := validEnv()
		delete(values, key)
		_, err := Load(env(values))
		if err == nil {
			t.Fatalf("missing %s: expected error", key)
		}
		if !strings.Contains(err.Error(), key) {
			t.Errorf("missing %s: error %q does not name the variable", key, err)
		}
	}
}

func TestLoadErrorsDoNotEchoSecrets(t *testing.T) {
	values := validEnv()
	values[EnvInternalToken] = "do-not-print-this-token"
	values[EnvInboundSecret] = "do-not-print-this-secret"
	delete(values, EnvDatabaseURL)

	_, err := Load(env(values))
	if err == nil {
		t.Fatal("expected missing DATABASE_URL error")
	}
	if strings.Contains(err.Error(), "do-not-print") {
		t.Fatalf("error leaked a secret value: %v", err)
	}
}

func TestLoadRejectsInvalidMaxRawBytes(t *testing.T) {
	for _, raw := range []string{"0", "-1", "abc", "2147483648", "10MiB"} {
		values := validEnv()
		values[EnvMaxRawBytes] = raw
		if _, err := Load(env(values)); err == nil {
			t.Errorf("max raw bytes %q: expected error", raw)
		}
	}
}

func TestLoadRejectsInvalidDomain(t *testing.T) {
	for _, domain := range []string{".", "bad domain", "a..b", "-bad.example", "bad-.example", "bad_example.test"} {
		values := validEnv()
		values[EnvDomain] = domain
		if _, err := Load(env(values)); err == nil {
			t.Errorf("domain %q: expected error", domain)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	if got := NormalizeDomain("  AGTIM.XYZ. "); got != "agtim.xyz" {
		t.Fatalf("NormalizeDomain = %q", got)
	}
}
