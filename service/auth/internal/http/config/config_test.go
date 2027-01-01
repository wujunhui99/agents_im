package config

import (
	"testing"
)

func TestNormalizeAndValidate(t *testing.T) {
	c := Config{}.Normalize()
	if c.Port != 8089 || c.AccessTokenTTL != 3600 || c.Host != "0.0.0.0" {
		t.Fatalf("defaults = %+v", c)
	}
	if c.WebBaseURL != "https://agtim.io" {
		t.Fatalf("default WebBaseURL = %q", c.WebBaseURL)
	}
	if err := c.Validate(); err == nil {
		t.Fatal("empty datasource must be rejected")
	}
	c.DataSource = "postgres://test"
	c.IssuerURL = "https://issuer.example/"
	c.ResourceURL = "https://mcp.example/"
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if c.IssuerURL != "https://issuer.example" || c.ResourceURL != "https://mcp.example" {
		t.Fatalf("trailing slashes not trimmed: %+v", c)
	}
}

func TestAgentOwnerFreeQuotaDefaultAndEnvOverride(t *testing.T) {
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "")
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()
	if c.AgentOwnerFreeQuota != 3 {
		t.Fatalf("default quota = %d, want 3", c.AgentOwnerFreeQuota)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid default quota config rejected: %v", err)
	}
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "5")
	c = c.Normalize()
	if c.AgentOwnerFreeQuota != 5 {
		t.Fatalf("env quota = %d, want 5", c.AgentOwnerFreeQuota)
	}
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "bogus")
	c = c.Normalize()
	if err := c.Validate(); err == nil {
		t.Fatal("invalid AGENT_OWNER_FREE_QUOTA must fail validation")
	}
}

func TestGoogleDefaultsAndDisabledByDefault(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()

	if c.Google.Enabled() {
		t.Fatal("Google must be disabled when ClientID/ClientSecret are empty")
	}
	if c.Google.RedirectURL != "https://agtim.io/c/auth/google/complete" {
		t.Fatalf("RedirectURL = %q, want SPA completion page", c.Google.RedirectURL)
	}
	if c.Google.Issuer != "https://accounts.google.com" {
		t.Fatalf("Issuer = %q", c.Google.Issuer)
	}
	if c.Google.CompleteURL != "https://agtim.io/c/auth/google/complete" {
		t.Fatalf("CompleteURL = %q", c.Google.CompleteURL)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled Google login must remain valid: %v", err)
	}
}

func TestMailWebBaseURLAndExtraReturnOriginsValidation(t *testing.T) {
	c := Config{
		DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example",
		WebBaseURL: "https://agtim.io/", MailWebBaseURL: " https://mail.agtim.io/ ",
		ExtraReturnOrigins: []string{"http://localhost:5174/"},
	}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("valid mail web config rejected: %v", err)
	}
	if c.MailWebBaseURL != "https://mail.agtim.io" || c.ExtraReturnOrigins[0] != "http://localhost:5174" {
		t.Fatalf("normalized = %+v", c)
	}
	for _, bad := range []string{"https://mail.agtim.io/path", "mail.agtim.io", "javascript:alert(1)", "https://user@mail.agtim.io"} {
		c.MailWebBaseURL = bad
		if err := c.Validate(); err == nil {
			t.Fatalf("MailWebBaseURL %q should be rejected", bad)
		}
	}
	c.MailWebBaseURL = "https://mail.agtim.io"
	c.ExtraReturnOrigins = []string{"https://evil.example/path"}
	if err := c.Validate(); err == nil {
		t.Fatal("invalid ExtraReturnOrigins should be rejected")
	}
}

// Social login resolves accounts in-process (local user adapter), so only
// Redis is required once Google/GitHub credentials are configured.
func TestGoogleEnabledRequiresRedisButNotUserRPC(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c.Google.ClientID = "client-id"
	c.Google.ClientSecret = "client-secret"
	c = c.Normalize()

	if err := c.Validate(); err == nil {
		t.Fatal("enabled Google login without SessionRedis must be rejected")
	}
	c.SessionRedis.Addr = "redis:6379"
	if err := c.Validate(); err != nil {
		t.Fatalf("valid Google config rejected: %v", err)
	}
}

func TestGitHubDefaultsAndDisabledByDefault(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()

	if c.GitHub.Enabled() {
		t.Fatal("GitHub must be disabled when ClientID/ClientSecret are empty")
	}
	if c.GitHub.RedirectURL != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("RedirectURL = %q, want SPA completion page", c.GitHub.RedirectURL)
	}
	if c.GitHub.CompleteURL != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("CompleteURL = %q", c.GitHub.CompleteURL)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled GitHub login must remain valid: %v", err)
	}
}

func TestGitHubEnabledRequiresRedirectCompleteAndRedis(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c.GitHub.ClientID = "client-id"
	c.GitHub.ClientSecret = "client-secret"
	c = c.Normalize()

	if err := c.Validate(); err == nil {
		t.Fatal("enabled GitHub login without SessionRedis must be rejected")
	}
	c.SessionRedis.Addr = "redis:6379"
	if err := c.Validate(); err != nil {
		t.Fatalf("valid GitHub config rejected: %v", err)
	}

	c.GitHub.CompleteURL = "/c/auth/github/complete"
	if err := c.Validate(); err == nil {
		t.Fatal("relative GitHub CompleteURL must be rejected")
	}
}

func TestSocialProviderRedirectValidation(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c.SessionRedis.Addr = "redis:6379"
	c.Google.ClientID = "id"
	c.Google.ClientSecret = "secret"
	c.Google.RedirectURL = "not-a-url"
	c = c.Normalize()
	if err := c.Validate(); err == nil {
		t.Fatal("relative Google RedirectURL must be rejected")
	}
}

func TestMailOnlyResourceHostsDefaultEnvAndValidation(t *testing.T) {
	t.Setenv("OAUTH_MAIL_ONLY_RESOURCE_HOSTS", "")
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()
	if len(c.MailOnlyResourceHosts) != 1 || c.MailOnlyResourceHosts[0] != "mail.agtim.io" {
		t.Fatalf("default mail-only hosts = %v", c.MailOnlyResourceHosts)
	}
	if !c.MailOnlyHost("MAIL.AGTIM.IO:443") || !c.MailOnlyResource("https://mail.agtim.io/mcp") {
		t.Fatal("default mail-only host must match mail.agtim.io")
	}
	if c.MailOnlyResource("https://agtim.io/mcp") || c.MailOnlyResource("https://mail.agtim.io.evil.example") {
		t.Fatal("non-mail resource must not be treated as mail-only")
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default mail-only host config rejected: %v", err)
	}

	t.Setenv("OAUTH_MAIL_ONLY_RESOURCE_HOSTS", "mail.example.test, mail2.example.test ")
	c = c.Normalize()
	if len(c.MailOnlyResourceHosts) != 2 || c.MailOnlyResourceHosts[0] != "mail.example.test" || c.MailOnlyResourceHosts[1] != "mail2.example.test" {
		t.Fatalf("env mail-only hosts = %v", c.MailOnlyResourceHosts)
	}
	if c.MailOnlyHost("mail.agtim.io") || !c.MailOnlyHost("mail.example.test") {
		t.Fatal("env override must replace the default mail-only hosts")
	}

	c.MailOnlyResourceHosts = []string{"https://mail.example.test"}
	if err := c.Validate(); err == nil {
		t.Fatal("mail-only resource host with scheme must be rejected")
	}
}
