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
	t.Setenv("MESSAGES_STORAGE_BACKEND", "postgres")

	path := filepath.Join("..", "..", "..", "..", "deploy", "k8s", "etc", "messages.yaml")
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
	// L1 必须随部署 yaml 下发；0 会静默关闭 L1（回滚开关），所以这里锁定默认值。
	if c.GroupMemberCache.LocalTTLMillis != 1000 || c.GroupMemberCache.LocalCapacity != 10000 {
		t.Fatalf("GroupMemberCache L1 = %dms/%d, want 1000ms/10000",
			c.GroupMemberCache.LocalTTLMillis, c.GroupMemberCache.LocalCapacity)
	}
	if c.RelationCache.Disabled {
		t.Fatal("RelationCache.Disabled = true, want the cache enabled by default")
	}
	if c.RelationCache.TTLSeconds != 60 {
		t.Fatalf("RelationCache.TTLSeconds = %d, want 60", c.RelationCache.TTLSeconds)
	}
	if c.RelationCache.LocalTTLMillis != 1000 || c.RelationCache.LocalCapacity != 10000 {
		t.Fatalf("RelationCache L1 = %dms/%d, want 1000ms/10000",
			c.RelationCache.LocalTTLMillis, c.RelationCache.LocalCapacity)
	}
	// public-id enrichment L1（issue #704 publicmap-cache）：默认必须开启，三类容量与
	// TTL/负缓存 TTL 必须随部署 yaml 下发，否则线上会静默退回默认值（或关闭缓存）。
	if !c.PublicMapCache.IsEnabled() {
		t.Fatal("PublicMapCache.Enabled = false, want the cache enabled by default")
	}
	if c.PublicMapCache.TTLSeconds != 600 || c.PublicMapCache.NegativeTTLSeconds != 30 {
		t.Fatalf("PublicMapCache TTL = %ds/%ds, want 600s/30s",
			c.PublicMapCache.TTLSeconds, c.PublicMapCache.NegativeTTLSeconds)
	}
	if c.PublicMapCache.AccountCapacity != 100000 ||
		c.PublicMapCache.GroupCapacity != 20000 || c.PublicMapCache.MessageCapacity != 20000 {
		t.Fatalf("PublicMapCache capacities = %+v, want 100000/20000/20000", c.PublicMapCache)
	}
	if c.FriendsRPC.Target == "" && len(c.FriendsRPC.Endpoints) == 0 {
		t.Fatal("FriendsRPC is unset in the deploy yaml (single-chat friendship check would fail at boot)")
	}
	if c.Pipeline.StateBuffer != 8192 || c.Pipeline.StateWorkers != 4 || c.Pipeline.StateBatchSize != 64 {
		t.Fatalf("pipeline state lane = %+v, want 8192/4/64", c.Pipeline)
	}
	if c.Pipeline.Buffer != 4096 || c.Pipeline.Workers != 8 {
		t.Fatalf("pipeline delivery lane = %+v, want 4096/8", c.Pipeline)
	}
	// #704 P1 批量写：组提交窗口/批量上限/事务超时/重试次数必须随部署 yaml 下发，
	// 否则线上会静默退回 writebatch 包默认值（同样是 3ms/32/5s/3，但不可观测）。
	if c.WriteBatch.WindowMillis != 3 || c.WriteBatch.MaxBatch != 32 ||
		c.WriteBatch.TxTimeoutMillis != 5000 || c.WriteBatch.Attempts != 3 {
		t.Fatalf("write batch = %+v, want 3ms/32/5000ms/3 attempts", c.WriteBatch)
	}
	// Postgres seq 号段预分配必须默认关闭：开启会改变 max_seq 的语义（预留水位，
	// 可能出现空洞），只能作为 A/B 显式打开。yaml 漏写会静默退回 0，这里锁定。
	if c.WriteBatch.SegmentSize != 0 {
		t.Fatalf("WriteBatch.SegmentSize = %d, want 0 (seq segments are opt-in)", c.WriteBatch.SegmentSize)
	}
	// 存储后端（issue #704 压测对比）：默认 postgres；redis 复用 CacheRedis 的
	// REDIS_* env；discard 门禁必须默认关闭；探针默认不监听。
	if c.Storage.Backend != "postgres" {
		t.Fatalf("Storage.Backend = %q, want postgres from MESSAGES_STORAGE_BACKEND", c.Storage.Backend)
	}
	if c.Storage.Redis.Addr != "redis:6379" || c.Storage.Redis.Password != "pw" || c.Storage.Redis.DB != 0 {
		t.Fatalf("Storage.Redis = %+v, want the REDIS_* values", c.Storage.Redis)
	}
	if c.Storage.Redis.KeyPrefix != "agents_im:msg:" {
		t.Fatalf("Storage.Redis.KeyPrefix = %q, want agents_im:msg:", c.Storage.Redis.KeyPrefix)
	}
	if c.Storage.AllowDiscard {
		t.Fatal("Storage.AllowDiscard must default to false")
	}
	if c.Probe.ListenOn != "" {
		t.Fatalf("Probe.ListenOn = %q, want empty (probe disabled by default)", c.Probe.ListenOn)
	}
}

// TestPublicMapCacheDefaultEnabled pins the "enabled unless explicitly disabled"
// contract: an omitted yaml block (zero value) must still build the cache, while
// Enabled: false is the rollback switch.
func TestPublicMapCacheDefaultEnabled(t *testing.T) {
	var omitted PublicMapCacheConfig
	if !omitted.IsEnabled() {
		t.Fatal("an omitted PublicMapCache block must default to enabled")
	}
	enabled, disabled := true, false
	if !(PublicMapCacheConfig{Enabled: &enabled}).IsEnabled() {
		t.Fatal("Enabled: true must stay enabled")
	}
	if (PublicMapCacheConfig{Enabled: &disabled}).IsEnabled() {
		t.Fatal("Enabled: false must disable the cache (rollback switch)")
	}
}

func TestHTTPListenAddrDefaultsTo8094(t *testing.T) {
	if got, want := (Config{}).HTTPListenAddr(), "0.0.0.0:8094"; got != want {
		t.Fatalf("HTTPListenAddr() = %q, want %q", got, want)
	}
	if got, want := (Config{HTTPPort: 9001}).HTTPListenAddr(), "0.0.0.0:9001"; got != want {
		t.Fatalf("HTTPListenAddr() with HTTPPort = %q, want %q", got, want)
	}
}
