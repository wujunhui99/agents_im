package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

// Regression for #657/#704: the aggregated gateway yaml must load through the same
// conf.MustLoad path the binary uses, including the optional Tracing/Redis blocks
// and the WS/gRPC faces alongside the HTTP domain configs.
func TestMustLoadGatewayYAML(t *testing.T) {
	var c Config
	conf.MustLoad("../../etc/gateway.yaml", &c, conf.UseEnv())
	if c.Name != "gateway" {
		t.Fatalf("name=%q", c.Name)
	}
	if c.Port != 8080 {
		t.Fatalf("http port=%d, want 8080", c.Port)
	}
	if c.WSPort != 8084 {
		t.Fatalf("ws port=%d, want 8084", c.WSPort)
	}
	if c.GatewayGRPC.ListenOn != "0.0.0.0:9101" {
		t.Fatalf("gateway grpc listen_on=%q", c.GatewayGRPC.ListenOn)
	}
	if c.MsgRPC.Target == "" {
		t.Fatal("msg rpc target is empty")
	}
	if c.User.UserRPC.Endpoints[0] != "127.0.0.1:9090" {
		t.Fatalf("user rpc endpoints=%v", c.User.UserRPC.Endpoints)
	}
	// perf round2: the session cache must default to 2s / 20k even when the yaml
	// has no SessionCache block (the field is non-optional so go-zero fills the
	// nested defaults).
	if c.SessionCache.TTLMillis != 2000 || c.SessionCache.MaxEntries != 20000 {
		t.Fatalf("session cache = %+v, want 2000ms/20000", c.SessionCache)
	}
}

// TestSessionCacheConfigEnvTags pins the rollback switch and the tuning knobs.
// go-zero's proc.Env caches values process-wide (see ws_test.go), so t.Setenv
// across cases is unreliable; assert the tags and parse a yaml override instead.
func TestSessionCacheConfigEnvTags(t *testing.T) {
	typ := reflect.TypeOf(SessionCacheConfig{})
	wantEnv := map[string]string{
		"TTLMillis":  "GATEWAY_SESSION_CACHE_TTL_MS",
		"MaxEntries": "GATEWAY_SESSION_CACHE_MAX_ENTRIES",
	}
	for field, env := range wantEnv {
		f, ok := typ.FieldByName(field)
		if !ok {
			t.Fatalf("field %s missing", field)
		}
		if tag := f.Tag.Get("json"); !strings.Contains(tag, "env="+env) {
			t.Fatalf("field %s json tag %q missing env=%s", field, tag, env)
		}
	}

	var cfg SessionCacheConfig
	if err := conf.LoadFromYamlBytes([]byte("TTLMillis: 500\nMaxEntries: 128\n"), &cfg); err != nil {
		t.Fatalf("load session cache yaml: %v", err)
	}
	if cfg.TTLMillis != 500 || cfg.MaxEntries != 128 {
		t.Fatalf("session cache yaml = %+v, want 500ms/128", cfg)
	}
}
