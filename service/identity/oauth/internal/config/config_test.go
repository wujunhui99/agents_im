package config

import (
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

func TestLoadShippedConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im")
	var c Config
	if err := conf.Load("../../etc/oauth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if c.Port != 8089 || c.AccessTokenTTL != 3600 || c.RefreshTokenTTL != 2592000 {
		t.Fatalf("config = %+v", c)
	}
	if c.IssuerURL != "http://127.0.0.1:8089" || c.ResourceURL != "http://127.0.0.1:8090" {
		t.Fatalf("issuer/resource = %q/%q", c.IssuerURL, c.ResourceURL)
	}
	if c.WebBaseURL != "http://127.0.0.1:5173" {
		t.Fatalf("web base url = %q", c.WebBaseURL)
	}
	if c.TokenAuth.AccessSecret == "" || c.DataSource == "" {
		t.Fatalf("secret/datasource did not load: %+v", c)
	}
}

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
	if c.Google.RedirectURL != DefaultGoogleRedirectURL {
		t.Fatalf("RedirectURL = %q, want %q", c.Google.RedirectURL, DefaultGoogleRedirectURL)
	}
	if c.Google.Issuer != "https://accounts.google.com" {
		t.Fatalf("Issuer = %q", c.Google.Issuer)
	}
	if c.Google.CompleteURL != "https://agtim.io/auth/google/complete" {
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

func TestGoogleEnabledRequiresRedisAndUserRPC(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c.Google.ClientID = "client-id"
	c.Google.ClientSecret = "client-secret"
	c = c.Normalize()

	if err := c.Validate(); err == nil {
		t.Fatal("enabled Google login without UserRPC/SessionRedis must be rejected")
	}

	c.UserRPC.Endpoints = []string{"identity-rpc:9090"}
	c.UserRPC.Timeout = 5000
	if err := c.Validate(); err == nil {
		t.Fatal("enabled Google login without SessionRedis must be rejected")
	}

	c.SessionRedis.Addr = "redis:6379"
	if err := c.Validate(); err != nil {
		t.Fatalf("valid Google config rejected: %v", err)
	}
}

func TestLoadProductionConfigEnablesGoogleFromEnv(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL":         "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im",
		"JWT_ACCESS_SECRET":    "test-jwt-secret",
		"REDIS_ADDR":           "redis:6379",
		"REDIS_PASSWORD":       "test-redis-password",
		"REDIS_DB":             "0",
		"GOOGLE_CLIENT_ID":     "google-client-id",
		"GOOGLE_CLIENT_SECRET": "google-client-secret",
		"GOOGLE_REDIRECT_URL":  "https://agtim.io/auth/google/callback",
		"GOOGLE_COMPLETE_URL":  "https://agtim.io/auth/google/complete",
	} {
		t.Setenv(key, value)
	}

	var c Config
	if err := conf.Load("../../../../../deploy/k8s/etc/oauth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load production oauth config: %v", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate production oauth config: %v", err)
	}
	if !c.Google.Enabled() {
		t.Fatal("Google login should be enabled when both credentials are set")
	}
	if c.Google.RedirectURL != "https://agtim.io/auth/google/callback" {
		t.Fatalf("RedirectURL = %q", c.Google.RedirectURL)
	}
	if c.Google.CompleteURL != "https://agtim.io/auth/google/complete" {
		t.Fatalf("CompleteURL = %q", c.Google.CompleteURL)
	}
	if len(c.UserRPC.Endpoints) != 1 || c.UserRPC.Endpoints[0] != "identity-rpc:9090" {
		t.Fatalf("UserRPC = %+v", c.UserRPC)
	}
	if c.SessionRedis.Addr != "redis:6379" || c.TokenAuth.AccessExpire != 86400 {
		t.Fatalf("session redis / login TTL = %+v / %d", c.SessionRedis, c.TokenAuth.AccessExpire)
	}
}

func TestGitHubDefaultsAndDisabledByDefault(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c = c.Normalize()

	if c.GitHub.Enabled() {
		t.Fatal("GitHub must be disabled when ClientID/ClientSecret are empty")
	}
	if c.GitHub.RedirectURL != DefaultGitHubRedirectURL {
		t.Fatalf("RedirectURL = %q, want %q", c.GitHub.RedirectURL, DefaultGitHubRedirectURL)
	}
	if c.GitHub.CompleteURL != "https://agtim.io/auth/github/complete" {
		t.Fatalf("CompleteURL = %q", c.GitHub.CompleteURL)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled GitHub login must remain valid: %v", err)
	}
}

func TestGitHubEnabledRequiresRedirectCompleteRedisAndUserRPC(t *testing.T) {
	c := Config{DataSource: "postgres://test", IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example"}
	c.TokenAuth.AccessSecret = "secret"
	c.GitHub.ClientID = "client-id"
	c.GitHub.ClientSecret = "client-secret"
	c = c.Normalize()

	if err := c.Validate(); err == nil {
		t.Fatal("enabled GitHub login without UserRPC/SessionRedis must be rejected")
	}

	c.UserRPC.Endpoints = []string{"identity-rpc:9090"}
	c.UserRPC.Timeout = 5000
	if err := c.Validate(); err == nil {
		t.Fatal("enabled GitHub login without SessionRedis must be rejected")
	}

	c.SessionRedis.Addr = "redis:6379"
	if err := c.Validate(); err != nil {
		t.Fatalf("valid GitHub config rejected: %v", err)
	}

	c.GitHub.CompleteURL = "/auth/github/complete"
	if err := c.Validate(); err == nil {
		t.Fatal("relative GitHub CompleteURL must be rejected")
	}
}

func TestLoadProductionConfigEnablesBothSocialLoginsFromEnv(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL":         "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im",
		"JWT_ACCESS_SECRET":    "test-jwt-secret",
		"REDIS_ADDR":           "redis:6379",
		"REDIS_PASSWORD":       "test-redis-password",
		"REDIS_DB":             "0",
		"GOOGLE_CLIENT_ID":     "google-client-id",
		"GOOGLE_CLIENT_SECRET": "google-client-secret",
		"GOOGLE_REDIRECT_URL":  "https://agtim.io/auth/google/callback",
		"GOOGLE_COMPLETE_URL":  "https://agtim.io/auth/google/complete",
		"GITHUB_CLIENT_ID":     "github-client-id",
		"GITHUB_CLIENT_SECRET": "github-client-secret",
		"GITHUB_REDIRECT_URL":  "https://agtim.io/auth/github/callback",
		"GITHUB_COMPLETE_URL":  "https://agtim.io/auth/github/complete",
	} {
		t.Setenv(key, value)
	}

	var c Config
	if err := conf.Load("../../../../../deploy/k8s/etc/oauth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load production oauth config: %v", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate production oauth config: %v", err)
	}
	if !c.Google.Enabled() || !c.GitHub.Enabled() {
		t.Fatalf("both social logins should be enabled: google=%v github=%v", c.Google.Enabled(), c.GitHub.Enabled())
	}
	if c.GitHub.RedirectURL != "https://agtim.io/auth/github/callback" {
		t.Fatalf("GitHub RedirectURL = %q", c.GitHub.RedirectURL)
	}
	if c.GitHub.CompleteURL != "https://agtim.io/auth/github/complete" {
		t.Fatalf("GitHub CompleteURL = %q", c.GitHub.CompleteURL)
	}
}
