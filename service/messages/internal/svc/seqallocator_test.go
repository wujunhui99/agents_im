package svc

import (
	"testing"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/seqalloc"
)

// TestResolveSeqAllocatorDefaults pins the unchanged default: an empty block is
// the Postgres conversation-row allocator, fail-closed on Redis errors, with the
// documented key prefix.
func TestResolveSeqAllocatorDefaults(t *testing.T) {
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_BACKEND", "")
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR", "")
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_REDIS_KEY_PREFIX", "")
	resolved, err := resolveSeqAllocatorConfig(config.SeqAllocatorConfig{}, appconfig.RedisConfig{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Backend != seqalloc.BackendPostgres {
		t.Fatalf("Backend = %q, want postgres", resolved.Backend)
	}
	if resolved.OnRedisError != seqalloc.OnRedisErrorFail {
		t.Fatalf("OnRedisError = %q, want fail", resolved.OnRedisError)
	}
	if resolved.Redis.KeyPrefix != seqalloc.DefaultKeyPrefix {
		t.Fatalf("KeyPrefix = %q, want %q", resolved.Redis.KeyPrefix, seqalloc.DefaultKeyPrefix)
	}
}

// TestResolveSeqAllocatorEnvOverrides pins the documented env switches.
func TestResolveSeqAllocatorEnvOverrides(t *testing.T) {
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_BACKEND", "redis")
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR", "fallback_postgres")
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_REDIS_KEY_PREFIX", "bench:seq")
	t.Setenv("REDIS_ADDR", "127.0.0.1:6380")

	resolved, err := resolveSeqAllocatorConfig(config.SeqAllocatorConfig{
		Backend: seqalloc.BackendPostgres, // env wins
		Redis:   config.SeqAllocatorRedisConfig{Addr: "yaml:6379"},
	}, appconfig.RedisConfig{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Backend != seqalloc.BackendRedis || resolved.OnRedisError != seqalloc.OnRedisErrorFallbackPostgres {
		t.Fatalf("resolved = %+v, want redis/fallback_postgres", resolved)
	}
	if resolved.Redis.KeyPrefix != "bench:seq:" {
		t.Fatalf("KeyPrefix = %q, want bench:seq:", resolved.Redis.KeyPrefix)
	}
	if resolved.Redis.Addr != "yaml:6379" {
		t.Fatalf("Addr = %q, want the yaml value (yaml wins over env for the address)", resolved.Redis.Addr)
	}
}

// TestResolveSeqAllocatorFallsBackToCacheRedis: a deployment that only sets
// CacheRedis needs no duplicate SeqAllocator.Redis block.
func TestResolveSeqAllocatorFallsBackToCacheRedis(t *testing.T) {
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_BACKEND", "redis")
	resolved, err := resolveSeqAllocatorConfig(config.SeqAllocatorConfig{}, appconfig.RedisConfig{
		Addr:     "cache-redis:6379",
		Password: "secret",
		DB:       2,
	})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Redis.Addr != "cache-redis:6379" || resolved.Redis.Password != "secret" || resolved.Redis.DB != 2 {
		t.Fatalf("Redis = %+v, want the CacheRedis values", resolved.Redis)
	}
}

// TestResolveSeqAllocatorRedisRequiresAddr: redis without any address is a
// startup error, not a runtime surprise.
func TestResolveSeqAllocatorRedisRequiresAddr(t *testing.T) {
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_BACKEND", "redis")
	t.Setenv("REDIS_ADDR", "")
	if _, err := resolveSeqAllocatorConfig(config.SeqAllocatorConfig{}, appconfig.RedisConfig{}); err == nil {
		t.Fatal("redis backend without an address must fail to resolve")
	}
}

// TestResolveSeqAllocatorRejectsUnknownValues: a typo fails at startup.
func TestResolveSeqAllocatorRejectsUnknownValues(t *testing.T) {
	t.Setenv("MESSAGES_SEQ_ALLOCATOR_BACKEND", "memcache")
	if _, err := resolveSeqAllocatorConfig(config.SeqAllocatorConfig{}, appconfig.RedisConfig{}); err == nil {
		t.Fatal("unknown backend must fail to resolve")
	}
}
