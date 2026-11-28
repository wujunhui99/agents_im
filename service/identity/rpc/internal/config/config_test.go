package config_test

import (
	"os"
	"path/filepath"
	"testing"

	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
	identityconfig "github.com/wujunhui99/agents_im/service/identity/rpc/internal/config"
	"github.com/zeromicro/go-zero/core/conf"
)

func TestIdentityRPCConfigLoadsRuntimeDependencies(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "identity-rpc.yaml")
	content := []byte(`Name: identity-rpc
ListenOn: 127.0.0.1:19090
TokenAuth:
  AccessSecret: "[REDACTED]"
  AccessExpire: 3600
DataSource: "[REDACTED]"
ResourceRPC:
  Endpoints:
    - 127.0.0.1:9096
  Timeout: 5000
UserRPC:
  Endpoints:
    - 127.0.0.1:19090
  Timeout: 5000
SessionRedis:
  Addr: 127.0.0.1:6379
  Password: ""
  DB: 0
`)
	if err := os.WriteFile(configPath, content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var cfg identityconfig.Config
	if err := conf.Load(configPath, &cfg); err != nil {
		t.Fatalf("load identity rpc config: %v", err)
	}
	if cfg.Name != "identity-rpc" || cfg.ListenOn != "127.0.0.1:19090" {
		t.Fatalf("server config mismatch: name=%q listenOn=%q", cfg.Name, cfg.ListenOn)
	}
	if cfg.TokenAuth != (commonconfig.JWTAuthConfig{AccessSecret: "[REDACTED]", AccessExpire: 3600}) {
		t.Fatalf("token auth config mismatch: accessSecretMatches=%v accessExpire=%d", cfg.TokenAuth.AccessSecret == "[REDACTED]", cfg.TokenAuth.AccessExpire)
	}
	if cfg.DataSource == "" {
		t.Fatalf("storage config mismatch: dataSourceEmpty=%v", cfg.DataSource == "")
	}
	if len(cfg.ResourceRPC.Endpoints) != 1 || cfg.ResourceRPC.Endpoints[0] != "127.0.0.1:9096" || cfg.ResourceRPC.Timeout != 5000 {
		t.Fatalf("resource rpc config mismatch: %+v", cfg.ResourceRPC)
	}
	if len(cfg.UserRPC.Endpoints) != 1 || cfg.UserRPC.Endpoints[0] != "127.0.0.1:19090" || cfg.UserRPC.Timeout != 5000 {
		t.Fatalf("user rpc config mismatch: %+v", cfg.UserRPC)
	}
	if cfg.SessionRedis != (commonconfig.RedisConfig{Addr: "127.0.0.1:6379", DB: 0}) {
		t.Fatalf("session redis config mismatch: %+v", cfg.SessionRedis)
	}
}
