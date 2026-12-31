package config

import (
	"testing"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/zrpc"
)

func TestLoadShippedConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://agents_im:agents_im@127.0.0.1:5432/agents_im")
	var c Config
	if err := conf.Load("../../etc/mcp-gateway.yaml", &c, conf.UseEnv()); err != nil {
		t.Fatalf("load config: %v", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if c.Port != 8090 || c.PublicURL != "http://127.0.0.1:8090" || c.IssuerURL != "http://127.0.0.1:8089" {
		t.Fatalf("config = %+v", c)
	}
	if c.TokenAuth.AccessSecret == "" {
		t.Fatal("TokenAuth.AccessSecret did not load")
	}
	if c.RateLimit.RPS != 5 || c.RateLimit.Burst != 10 {
		t.Fatalf("rate limit = %+v", c.RateLimit)
	}
	if len(c.MailOnlyHosts) != 1 || c.MailOnlyHosts[0] != "mail.agtim.io" {
		t.Fatalf("mail-only hosts = %v, want [mail.agtim.io]", c.MailOnlyHosts)
	}
	if len(c.MsgRPC.Endpoints) == 0 || len(c.SocialRPC.Endpoints) == 0 || len(c.IdentityRPC.Endpoints) == 0 || len(c.ResourceRPC.Endpoints) == 0 {
		t.Fatalf("rpc endpoints = msg:%v social:%v identity:%v resource:%v", c.MsgRPC.Endpoints, c.SocialRPC.Endpoints, c.IdentityRPC.Endpoints, c.ResourceRPC.Endpoints)
	}
}

func TestValidateRequiresCoreFields(t *testing.T) {
	base := Config{
		PublicURL: "https://mcp.example", IssuerURL: "https://issuer.example",
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "secret"},
	}.Normalize()
	if err := base.Validate(); err == nil {
		// RPC endpoints are still missing; validation must catch that too.
		t.Fatal("expected missing RPC config to be rejected")
	}

	base.MsgRPC.Endpoints = []string{"127.0.0.1:1"}
	base.SocialRPC.Endpoints = []string{"127.0.0.1:2"}
	base.IdentityRPC.Endpoints = []string{"127.0.0.1:3"}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestTokenCacheDefaultsAndValidation(t *testing.T) {
	cfg := Config{}.Normalize()
	if cfg.TokenCache.MaxEntries != 10000 {
		t.Fatalf("MaxEntries = %d, want 10000", cfg.TokenCache.MaxEntries)
	}
	if cfg.TokenCache.TTLMillis != 30000 {
		t.Fatalf("TTLMillis = %d, want 30s default", cfg.TokenCache.TTLMillis)
	}
	if cfg.TokenCache.Disabled {
		t.Fatal("token cache must be enabled by default")
	}

	disabled := Config{TokenCache: TokenCacheConfig{Disabled: true}}.Normalize()
	if !disabled.TokenCache.Disabled || disabled.TokenCache.TTLMillis != 30000 {
		t.Fatalf("disabled config = %+v", disabled.TokenCache)
	}
}

func TestMailboxConfigIsOptionalButTokenRequiredWhenConfigured(t *testing.T) {
	base := Config{
		PublicURL: "https://mcp.example", IssuerURL: "https://issuer.example",
		DataSource:  "postgres://test",
		TokenAuth:   appconfig.JWTAuthConfig{AccessSecret: "secret"},
		MsgRPC:      zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:1"}},
		SocialRPC:   zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:2"}},
		IdentityRPC: zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:3"}},
	}
	if err := base.Normalize().Validate(); err != nil {
		t.Fatalf("mailbox must be optional: %v", err)
	}

	withMail := base.Normalize()
	withMail.Mailbox.BaseURL = "http://mailbox:8091/"
	if err := withMail.Validate(); err == nil {
		t.Fatal("mailbox base URL without internal token must be rejected")
	}
	withMail.Mailbox.InternalToken = "test-token"
	withMail = withMail.Normalize()
	if err := withMail.Validate(); err != nil {
		t.Fatalf("configured mailbox rejected: %v", err)
	}
	if withMail.Mailbox.BaseURL != "http://mailbox:8091" || withMail.Mailbox.TimeoutMs != 10000 {
		t.Fatalf("mailbox normalized = %+v", withMail.Mailbox)
	}
}

func TestMailpayConfigIsOptionalButTokenRequiredWhenConfigured(t *testing.T) {
	base := Config{
		PublicURL: "https://mcp.example", IssuerURL: "https://issuer.example",
		DataSource:  "postgres://test",
		TokenAuth:   appconfig.JWTAuthConfig{AccessSecret: "secret"},
		MsgRPC:      zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:1"}},
		SocialRPC:   zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:2"}},
		IdentityRPC: zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:3"}},
	}
	if err := base.Normalize().Validate(); err != nil {
		t.Fatalf("mailpay must be optional: %v", err)
	}

	withMailpay := base.Normalize()
	withMailpay.Mailpay.BaseURL = "http://mailpay:8790/"
	if err := withMailpay.Validate(); err == nil {
		t.Fatal("mailpay base URL without internal token must be rejected")
	}
	withMailpay.Mailpay.InternalToken = "test-token"
	withMailpay = withMailpay.Normalize()
	if err := withMailpay.Validate(); err != nil {
		t.Fatalf("configured mailpay rejected: %v", err)
	}
	if withMailpay.Mailpay.BaseURL != "http://mailpay:8790" || withMailpay.Mailpay.TimeoutMs != 10000 {
		t.Fatalf("mailpay normalized = %+v", withMailpay.Mailpay)
	}
}

func TestMailOnlyHostsNormalizeAndValidate(t *testing.T) {
	base := Config{
		PublicURL: "https://mcp.example", IssuerURL: "https://issuer.example",
		DataSource:  "postgres://test",
		TokenAuth:   appconfig.JWTAuthConfig{AccessSecret: "secret"},
		MsgRPC:      zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:1"}},
		SocialRPC:   zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:2"}},
		IdentityRPC: zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:3"}},
		MailOnlyHosts: []string{
			" Mail.AGTIM.io. ", "mail.agtim.io", "", "  ",
		},
	}
	cfg := base.Normalize()
	if len(cfg.MailOnlyHosts) != 1 || cfg.MailOnlyHosts[0] != "mail.agtim.io" {
		t.Fatalf("normalized hosts = %v, want [mail.agtim.io]", cfg.MailOnlyHosts)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid mail-only host rejected: %v", err)
	}
	for _, invalid := range []string{
		"https://mail.agtim.io/mcp",
		"*.agtim.io",
		"mail.agtim.io:443",
		"mail.agtim.io/path",
	} {
		bad := base.Normalize()
		bad.MailOnlyHosts = []string{invalid}
		if err := bad.Validate(); err == nil {
			t.Fatalf("invalid mail-only host %q accepted", invalid)
		}
	}
}
