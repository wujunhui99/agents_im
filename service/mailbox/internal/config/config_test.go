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
		EnvGrantToken:    "test-grant-token",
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
	if c.FreeQuota != DefaultFreeQuota {
		t.Errorf("FreeQuota = %d, want %d", c.FreeQuota, DefaultFreeQuota)
	}
	if DefaultFreeQuota != 3 || c.FreeQuota != 3 {
		t.Errorf("Default free quota = %d/%d, want 3", DefaultFreeQuota, c.FreeQuota)
	}
	if len(c.AllowedDomains) != 1 || c.AllowedDomains[0] != DefaultDomain {
		t.Errorf("AllowedDomains = %v, want [%s]", c.AllowedDomains, DefaultDomain)
	}
	if c.DefaultDomain != DefaultDomain {
		t.Errorf("DefaultDomain = %q, want %q", c.DefaultDomain, DefaultDomain)
	}
	if DefaultIdentityRPC != "127.0.0.1:9090" || c.IdentityRPCEndpoint != DefaultIdentityRPC {
		t.Errorf("IdentityRPCEndpoint = %q, want 127.0.0.1:9090", c.IdentityRPCEndpoint)
	}
	if DefaultSocialRPC != "127.0.0.1:9092" || c.SocialRPCEndpoint != DefaultSocialRPC {
		t.Errorf("SocialRPCEndpoint = %q, want 127.0.0.1:9092", c.SocialRPCEndpoint)
	}
}

func TestLoadOverridesAndNormalizes(t *testing.T) {
	values := validEnv()
	values[EnvAddr] = "127.0.0.1:18091"
	values[EnvDomain] = "  Example.TEST. "
	values[EnvMaxRawBytes] = "2048"
	values[EnvIdentityRPC] = " identity-rpc:9090 "
	values[EnvSocialRPC] = "social-rpc:9092"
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
	if len(c.AllowedDomains) != 1 || c.AllowedDomains[0] != "example.test" {
		t.Errorf("AllowedDomains = %v, want [example.test]", c.AllowedDomains)
	}
	if c.DefaultDomain != "example.test" {
		t.Errorf("DefaultDomain = %q, want example.test", c.DefaultDomain)
	}
	if c.IdentityRPCEndpoint != "identity-rpc:9090" {
		t.Errorf("IdentityRPCEndpoint = %q", c.IdentityRPCEndpoint)
	}
	if c.SocialRPCEndpoint != "social-rpc:9092" {
		t.Errorf("SocialRPCEndpoint = %q", c.SocialRPCEndpoint)
	}
}

func TestLoadRequiresSecretEnvironment(t *testing.T) {
	for _, key := range []string{EnvDatabaseURL, EnvInternalToken, EnvInboundSecret, EnvGrantToken} {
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

func TestLoadRejectsReusedGrantToken(t *testing.T) {
	values := validEnv()
	values[EnvGrantToken] = values[EnvInternalToken]
	_, err := Load(env(values))
	if err == nil {
		t.Fatal("expected reused grant token to be rejected")
	}
	if !strings.Contains(err.Error(), EnvGrantToken) {
		t.Errorf("error %q does not name %s", err, EnvGrantToken)
	}
	if strings.Contains(err.Error(), values[EnvGrantToken]) {
		t.Errorf("error leaked a secret value: %v", err)
	}
}

func TestLoadDomainsAndFreeQuota(t *testing.T) {
	values := validEnv()
	values[EnvDomain] = "agtim.xyz"
	values[EnvAllowedDomains] = " AGTIM.IO , agtim.xyz , agtim.io. , "
	values[EnvDefaultDomain] = "agtim.io"
	values[EnvFreeQuota] = "5"
	c, err := Load(env(values))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.AllowedDomains) != 2 || c.AllowedDomains[0] != "agtim.io" || c.AllowedDomains[1] != "agtim.xyz" {
		t.Errorf("AllowedDomains = %v", c.AllowedDomains)
	}
	if c.DefaultDomain != "agtim.io" {
		t.Errorf("DefaultDomain = %q", c.DefaultDomain)
	}
	if c.FreeQuota != 5 {
		t.Errorf("FreeQuota = %d", c.FreeQuota)
	}
}

func TestLoadRejectsInvalidDomainConfiguration(t *testing.T) {
	t.Run("empty allowed entry", func(t *testing.T) {
		values := validEnv()
		values[EnvAllowedDomains] = " , ,"
		if _, err := Load(env(values)); err == nil || !strings.Contains(err.Error(), EnvAllowedDomains) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid allowed domain", func(t *testing.T) {
		values := validEnv()
		values[EnvAllowedDomains] = "agtim.io,bad domain"
		if _, err := Load(env(values)); err == nil || !strings.Contains(err.Error(), EnvAllowedDomains) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("default outside allowed list", func(t *testing.T) {
		values := validEnv()
		values[EnvAllowedDomains] = "agtim.io"
		values[EnvDefaultDomain] = "agtim.xyz"
		if _, err := Load(env(values)); err == nil || !strings.Contains(err.Error(), EnvDefaultDomain) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("legacy default omitted from allowed list", func(t *testing.T) {
		values := validEnv()
		values[EnvAllowedDomains] = "agtim.io"
		if _, err := Load(env(values)); err == nil {
			t.Fatal("expected default domain outside allowed list to be rejected")
		}
	})
	t.Run("explicit default outside allowed list", func(t *testing.T) {
		values := validEnv()
		values[EnvAllowedDomains] = "agtim.io"
		values[EnvDefaultDomain] = "agtim.example"
		if _, err := Load(env(values)); err == nil {
			t.Fatal("expected default domain outside allowed list to be rejected")
		}
	})
}

func TestLoadRejectsInvalidFreeQuota(t *testing.T) {
	for _, raw := range []string{"0", "-1", "abc", "2.5", "999999999999999999999"} {
		values := validEnv()
		values[EnvFreeQuota] = raw
		if _, err := Load(env(values)); err == nil || !strings.Contains(err.Error(), EnvFreeQuota) {
			t.Errorf("free quota %q: error = %v", raw, err)
		}
	}
}

func TestLoadErrorsDoNotEchoSecrets(t *testing.T) {
	values := validEnv()
	values[EnvInternalToken] = "do-not-print-this-token"
	values[EnvInboundSecret] = "do-not-print-this-secret"
	values[EnvGrantToken] = "do-not-print-this-grant-token"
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
