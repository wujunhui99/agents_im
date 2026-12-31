package config

import (
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/zrpc"
)

func TestLoadShippedMergedConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	t.Setenv("GITHUB_CLIENT_ID", "")
	t.Setenv("GITHUB_CLIENT_SECRET", "")
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "")

	var c Config
	if err := conf.Load("../../etc/auth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	c = c.Normalize()
	if err := c.ValidateNormalized(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if c.Name != "auth" {
		t.Fatalf("Name = %q", c.Name)
	}
	if c.RPC.ListenOn != "0.0.0.0:9090" || c.RPC.Name != "auth" {
		t.Fatalf("RPC = %+v", c.RPC)
	}
	if c.HTTP.Host != "0.0.0.0" || c.HTTP.Port != 8089 || c.HTTPAddr() != "0.0.0.0:8089" {
		t.Fatalf("HTTP = %+v addr=%q", c.HTTP, c.HTTPAddr())
	}
	if c.TokenAuth.AccessExpire != 86400 || c.HTTP.AccessTokenTTL != 3600 {
		t.Fatalf("login TTL / oauth TTL = %d / %d", c.TokenAuth.AccessExpire, c.HTTP.AccessTokenTTL)
	}
	if c.HTTP.RefreshTokenTTL != 2592000 || c.HTTP.AuthCodeTTL != 300 {
		t.Fatalf("oauth TTLs = %+v", c.HTTP)
	}
	if c.HTTP.IssuerURL != "http://127.0.0.1:8089" || c.HTTP.ResourceURL != "http://127.0.0.1:8090" || c.HTTP.WebBaseURL != "http://127.0.0.1:5173" {
		t.Fatalf("HTTP URLs = %+v", c.HTTP)
	}
	if c.TokenAuth.AccessSecret == "" || c.DataSource == "" {
		t.Fatalf("secret/datasource did not load: %+v", c)
	}
	if len(c.ResourceRPC.Endpoints) != 1 || c.ResourceRPC.Endpoints[0] != "127.0.0.1:9096" {
		t.Fatalf("ResourceRPC = %+v", c.ResourceRPC)
	}
	if c.SessionRedis.Addr != "localhost:6379" {
		t.Fatalf("SessionRedis = %+v", c.SessionRedis)
	}
	for name, rpc := range map[string]zrpc.RpcClientConf{"BFF.AuthRPC": c.BFF.AuthRPC, "BFF.UserRPC": c.BFF.UserRPC} {
		if len(rpc.Endpoints) != 1 || rpc.Endpoints[0] != "127.0.0.1:9090" || !rpc.NonBlock || rpc.Timeout != 5000 {
			t.Fatalf("%s = %+v, want loopback 127.0.0.1:9090 non-blocking timeout 5000", name, rpc)
		}
	}
	if c.AgentOwnerFreeQuota != 3 {
		t.Fatalf("quota = %d, want 3", c.AgentOwnerFreeQuota)
	}
	if c.HTTP.Google.Enabled() || c.HTTP.GitHub.Enabled() {
		t.Fatal("social login must be disabled without client credentials")
	}
	if c.HTTP.Google.RedirectURL != "https://agtim.io/c/auth/google/complete" {
		t.Fatalf("Google default RedirectURL = %q", c.HTTP.Google.RedirectURL)
	}
	if c.HTTP.GitHub.RedirectURL != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("GitHub default RedirectURL = %q", c.HTTP.GitHub.RedirectURL)
	}
}

func TestLoadShippedConfigEnablesSocialFromEnv(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL":           "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im",
		"GOOGLE_CLIENT_ID":       "google-client-id",
		"GOOGLE_CLIENT_SECRET":   "google-client-secret",
		"GOOGLE_REDIRECT_URL":    "https://agtim.io/c/auth/google/complete",
		"GOOGLE_COMPLETE_URL":    "https://agtim.io/c/auth/google/complete",
		"GITHUB_CLIENT_ID":       "github-client-id",
		"GITHUB_CLIENT_SECRET":   "github-client-secret",
		"GITHUB_REDIRECT_URL":    "https://agtim.io/c/auth/github/complete",
		"GITHUB_COMPLETE_URL":    "https://agtim.io/c/auth/github/complete",
		"MAIL_WEB_BASE_URL":      "https://mail.agtim.io",
		"AGENT_OWNER_FREE_QUOTA": "",
	} {
		t.Setenv(key, value)
	}
	var c Config
	if err := conf.Load("../../etc/auth.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	c = c.Normalize()
	if err := c.ValidateNormalized(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if !c.HTTP.Google.Enabled() || !c.HTTP.GitHub.Enabled() {
		t.Fatalf("social logins should be enabled: google=%v github=%v", c.HTTP.Google.Enabled(), c.HTTP.GitHub.Enabled())
	}
	if c.HTTP.Google.RedirectURL != "https://agtim.io/c/auth/google/complete" {
		t.Fatalf("Google RedirectURL = %q", c.HTTP.Google.RedirectURL)
	}
	if c.HTTP.GitHub.RedirectURL != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("GitHub RedirectURL = %q", c.HTTP.GitHub.RedirectURL)
	}
	if c.HTTP.MailWebBaseURL != "https://mail.agtim.io" {
		t.Fatalf("MailWebBaseURL = %q", c.HTTP.MailWebBaseURL)
	}
	// The two token managers keep distinct TTLs over the shared secret.
	if c.TokenAuth.AccessExpire != 86400 || c.HTTP.AccessTokenTTL != 3600 {
		t.Fatalf("login TTL / oauth TTL = %d / %d", c.TokenAuth.AccessExpire, c.HTTP.AccessTokenTTL)
	}
	oauthCfg := c.OAuthConfig()
	if oauthCfg.TokenAuth.AccessSecret != c.TokenAuth.AccessSecret || oauthCfg.TokenAuth.AccessExpire != 86400 || oauthCfg.AccessTokenTTL != 3600 {
		t.Fatalf("OAuthConfig TTL projection = %+v", oauthCfg.TokenAuth)
	}
	if oauthCfg.Google.ClientID != "google-client-id" || oauthCfg.GitHub.ClientID != "github-client-id" {
		t.Fatalf("OAuthConfig providers = google:%q github:%q", oauthCfg.Google.ClientID, oauthCfg.GitHub.ClientID)
	}
}

func TestNormalizeDefaultsAndValidate(t *testing.T) {
	c := Config{}.Normalize()
	if c.Name != "auth" {
		t.Fatalf("Name = %q", c.Name)
	}
	if c.RPC.ListenOn != "0.0.0.0:9090" {
		t.Fatalf("RPC.ListenOn = %q", c.RPC.ListenOn)
	}
	if c.HTTP.Host != "0.0.0.0" || c.HTTP.Port != 8089 {
		t.Fatalf("HTTP defaults = %+v", c.HTTP)
	}
	if c.TokenAuth.AccessExpire != 86400 || c.HTTP.AccessTokenTTL != 3600 {
		t.Fatalf("TTL defaults = %d / %d", c.TokenAuth.AccessExpire, c.HTTP.AccessTokenTTL)
	}
	if c.HTTP.WebBaseURL != "https://agtim.io" {
		t.Fatalf("WebBaseURL = %q", c.HTTP.WebBaseURL)
	}
	if c.HTTP.Google.RedirectURL != "https://agtim.io/c/auth/google/complete" || c.HTTP.Google.CompleteURL != "https://agtim.io/c/auth/google/complete" {
		t.Fatalf("Google defaults = %+v", c.HTTP.Google)
	}
	if c.HTTP.GitHub.RedirectURL != "https://agtim.io/c/auth/github/complete" || c.HTTP.GitHub.CompleteURL != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("GitHub defaults = %+v", c.HTTP.GitHub)
	}
	if err := c.ValidateNormalized(); err == nil {
		t.Fatal("empty datasource/resource must be rejected")
	}

	c.DataSource = "postgres://test"
	c.ResourceRPC.Endpoints = []string{"resource-rpc:9096"}
	c.HTTP.IssuerURL = "https://issuer.example/"
	c.HTTP.ResourceURL = "https://mcp.example/"
	c = c.Normalize()
	if err := c.ValidateNormalized(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if c.HTTP.IssuerURL != "https://issuer.example" || c.HTTP.ResourceURL != "https://mcp.example" {
		t.Fatalf("trailing slashes not trimmed: %+v", c.HTTP)
	}

	c.ResourceRPC.Endpoints = nil
	if err := c.ValidateNormalized(); err == nil {
		t.Fatal("missing ResourceRPC must be rejected")
	}
}

func TestBFFLoopbackDefaultsAndOverrides(t *testing.T) {
	base := Config{
		DataSource:  "postgres://test",
		ResourceRPC: zrpc.RpcClientConf{Endpoints: []string{"resource-rpc:9096"}},
		RPC:         zrpc.RpcServerConf{ListenOn: "0.0.0.0:19090"},
		HTTP: HTTPConfig{
			IssuerURL:   "https://issuer.example",
			ResourceURL: "https://mcp.example",
		},
	}
	c := base.Normalize()
	if err := c.ValidateNormalized(); err != nil {
		t.Fatalf("normalized config rejected: %v", err)
	}
	for name, rpc := range map[string]zrpc.RpcClientConf{"BFF.AuthRPC": c.BFF.AuthRPC, "BFF.UserRPC": c.BFF.UserRPC} {
		if len(rpc.Endpoints) != 1 || rpc.Endpoints[0] != "127.0.0.1:19090" || !rpc.NonBlock || rpc.Timeout != 5000 {
			t.Fatalf("%s = %+v, want derived loopback 127.0.0.1:19090", name, rpc)
		}
	}

	// Explicit endpoints are kept; NonBlock is still forced on so building the
	// HTTP handler before the gRPC listener cannot deadlock.
	c.BFF.AuthRPC = zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:19999"}, Timeout: 1234, NonBlock: false}
	c.BFF.UserRPC = zrpc.RpcClientConf{Target: "127.0.0.1:19998"}
	c = c.Normalize()
	if len(c.BFF.AuthRPC.Endpoints) != 1 || c.BFF.AuthRPC.Endpoints[0] != "127.0.0.1:19999" || c.BFF.AuthRPC.Timeout != 1234 || !c.BFF.AuthRPC.NonBlock {
		t.Fatalf("explicit BFF.AuthRPC = %+v", c.BFF.AuthRPC)
	}
	if c.BFF.UserRPC.Target != "127.0.0.1:19998" || c.BFF.UserRPC.Timeout != 5000 || !c.BFF.UserRPC.NonBlock {
		t.Fatalf("explicit BFF.UserRPC = %+v", c.BFF.UserRPC)
	}
}

func TestValidateRequiresSharedFields(t *testing.T) {
	base := Config{}.Normalize()
	base.DataSource = "postgres://test"
	base.ResourceRPC.Endpoints = []string{"resource-rpc:9096"}
	base.HTTP.IssuerURL = "https://issuer.example"
	base.HTTP.ResourceURL = "https://mcp.example"
	if err := base.ValidateNormalized(); err != nil {
		t.Fatalf("base valid config rejected: %v", err)
	}
	noIssuer := base
	noIssuer.HTTP.IssuerURL = ""
	if err := noIssuer.ValidateNormalized(); err == nil {
		t.Fatal("missing IssuerURL must be rejected")
	}
	noResource := base
	noResource.HTTP.ResourceURL = ""
	if err := noResource.ValidateNormalized(); err == nil {
		t.Fatal("missing ResourceURL must be rejected")
	}
	noSecret := base
	noSecret.TokenAuth.AccessSecret = ""
	if err := noSecret.ValidateNormalized(); err == nil {
		t.Fatal("missing TokenAuth.AccessSecret must be rejected")
	}

	withGoogle := base
	withGoogle.HTTP.Google.ClientID = "id"
	withGoogle.HTTP.Google.ClientSecret = "secret"
	if err := withGoogle.ValidateNormalized(); err == nil {
		t.Fatal("social login without SessionRedis must be rejected")
	}
	withGoogle.SessionRedis.Addr = "redis:6379"
	if err := withGoogle.ValidateNormalized(); err != nil {
		t.Fatalf("social login config without UserRPC rejected: %v", err)
	}
}

func TestAgentOwnerFreeQuotaEnvOverride(t *testing.T) {
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "5")
	c := Config{DataSource: "postgres://test", ResourceRPC: Config{}.ResourceRPC}
	c.HTTP.IssuerURL = "https://issuer.example"
	c.HTTP.ResourceURL = "https://mcp.example"
	c.ResourceRPC.Endpoints = []string{"resource-rpc:9096"}
	c = c.Normalize()
	if c.AgentOwnerFreeQuota != 5 {
		t.Fatalf("quota = %d, want 5", c.AgentOwnerFreeQuota)
	}
	if c.OAuthConfig().AgentOwnerFreeQuota != 5 {
		t.Fatalf("OAuthConfig quota = %d, want 5", c.OAuthConfig().AgentOwnerFreeQuota)
	}
	t.Setenv("AGENT_OWNER_FREE_QUOTA", "bogus")
	c = c.Normalize()
	if err := c.ValidateNormalized(); err == nil {
		t.Fatal("invalid AGENT_OWNER_FREE_QUOTA must fail validation")
	}
}

func TestIdentityInternalTokenEnvFallback(t *testing.T) {
	t.Setenv("IDENTITY_INTERNAL_TOKEN", "internal-test-token")
	c := Config{}.Normalize()
	if c.IdentityInternalToken != "internal-test-token" {
		t.Fatalf("IdentityInternalToken = %q", c.IdentityInternalToken)
	}
	if c.OAuthConfig().IdentityInternalToken != "internal-test-token" {
		t.Fatalf("OAuthConfig IdentityInternalToken = %q", c.OAuthConfig().IdentityInternalToken)
	}
}
