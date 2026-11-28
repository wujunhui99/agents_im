package config

import (
	"path/filepath"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

// TestDeployMsgRPCConfigBinds loads the k8s etc file so a yaml/struct drift (the
// classic "added a knob to the struct, forgot the deploy yaml" bug) fails here
// instead of at rollout time. It also pins the #704 knobs: error-only SQL logging,
// the member/relation caches, and the deferred-state pipeline lane.
func TestDeployMsgRPCConfigBinds(t *testing.T) {
	// Missing env placeholders expand to "" under conf.UseEnv; parsing must still work.
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("REDIS_PASSWORD", "pw")
	t.Setenv("REDIS_DB", "0")
	t.Setenv("DATABASE_URL", "postgres://user:pw@postgres:5432/db?sslmode=disable")
	t.Setenv("AGENTS_IM_OTLP_ENDPOINT", "")

	path := filepath.Join("..", "..", "..", "..", "..", "deploy", "k8s", "etc", "msg-rpc.yaml")
	var c Config
	conf.MustLoad(path, &c, conf.UseEnv())

	if got, want := c.Log.Level, "error"; got != want {
		t.Fatalf("Log.Level = %q, want %q (P0-1 disables per-SQL info logging)", got, want)
	}
	if c.CacheRedis.Addr != "redis:6379" {
		t.Fatalf("CacheRedis.Addr = %q, want the REDIS_ADDR env value", c.CacheRedis.Addr)
	}
	if c.GroupMemberCache.Disabled {
		t.Fatal("GroupMemberCache.Disabled = true, want the cache enabled by default")
	}
	if c.GroupMemberCache.TTLSeconds != 45 {
		t.Fatalf("GroupMemberCache.TTLSeconds = %d, want 45", c.GroupMemberCache.TTLSeconds)
	}
	if c.RelationCache.Disabled {
		t.Fatal("RelationCache.Disabled = true, want the cache enabled by default")
	}
	if c.RelationCache.TTLSeconds != 60 {
		t.Fatalf("RelationCache.TTLSeconds = %d, want 60", c.RelationCache.TTLSeconds)
	}
	if c.FriendsRPC.Target == "" && len(c.FriendsRPC.Endpoints) == 0 {
		t.Fatal("FriendsRPC is unset in the deploy yaml (single-chat friendship check would fail at boot)")
	}
	if c.Pipeline.StateBuffer != 8192 || c.Pipeline.StateWorkers != 4 || c.Pipeline.StateBatchSize != 32 {
		t.Fatalf("pipeline state lane = %+v, want 8192/4/32", c.Pipeline)
	}
	if c.Pipeline.Buffer != 4096 || c.Pipeline.Workers != 8 {
		t.Fatalf("pipeline delivery lane = %+v, want 4096/8", c.Pipeline)
	}
}
