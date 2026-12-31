package svc

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/seqalloc"
)

// resolveSeqAllocatorConfig merges the SeqAllocator yaml block with its env
// overrides and the shared Redis connection settings. env wins over yaml, the
// same convention as WriteBatch/Storage:
//
//	MESSAGES_SEQ_ALLOCATOR_BACKEND           postgres|redis
//	MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR    fail|fallback_postgres
//	MESSAGES_SEQ_ALLOCATOR_REDIS_KEY_PREFIX  key namespace
//
// Redis Addr/Password/DB fall back to the SeqAllocator block, then CacheRedis,
// then REDIS_ADDR / REDIS_PASSWORD / REDIS_DB, so a deployment that already
// configures Redis needs no new connection settings.
func resolveSeqAllocatorConfig(cfg config.SeqAllocatorConfig, cache appconfig.RedisConfig) (seqalloc.Config, error) {
	backend := strings.TrimSpace(os.Getenv("MESSAGES_SEQ_ALLOCATOR_BACKEND"))
	if backend == "" {
		backend = cfg.Backend
	}
	onRedisError := strings.TrimSpace(os.Getenv("MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR"))
	if onRedisError == "" {
		onRedisError = cfg.OnRedisError
	}
	keyPrefix := strings.TrimSpace(os.Getenv("MESSAGES_SEQ_ALLOCATOR_REDIS_KEY_PREFIX"))
	if keyPrefix == "" {
		keyPrefix = cfg.Redis.KeyPrefix
	}

	resolved := seqalloc.Config{
		Backend:      backend,
		OnRedisError: onRedisError,
		Redis: seqalloc.RedisConfig{
			Addr: firstNonEmpty(
				strings.TrimSpace(os.ExpandEnv(cfg.Redis.Addr)),
				strings.TrimSpace(cache.Addr),
				strings.TrimSpace(os.Getenv("REDIS_ADDR")),
				strings.TrimSpace(os.Getenv("AGENTS_IM_REDIS_ADDR")),
			),
			Password: firstNonEmpty(
				cfg.Redis.Password,
				cache.Password,
				os.Getenv("REDIS_PASSWORD"),
				os.Getenv("AGENTS_IM_REDIS_PASSWORD"),
			),
			DB:        cfg.Redis.DB,
			KeyPrefix: keyPrefix,
		},
	}
	if resolved.Redis.DB == 0 {
		resolved.Redis.DB = cache.DB
	}
	return resolved.Normalize()
}

// buildSeqAllocator constructs the Redis allocator when Backend=redis. It
// returns (nil, nil) for postgres, which keeps the historical conversation-row
// allocation.
//
// The startup check is fail-closed by default: an unreachable Redis stops the
// process instead of accepting sends that would all fail. With
// OnRedisError=fallback_postgres the allocator is not a hard dependency (each
// send can fall back to the row), so an unreachable Redis is only logged — the
// process still starts and /readyz reports the dependency as optional.
func buildSeqAllocator(cfg seqalloc.Config) (*seqalloc.Redis, error) {
	if cfg.Backend != seqalloc.BackendRedis {
		return nil, nil
	}
	allocator, err := seqalloc.NewRedis(cfg.Redis)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	pingErr := allocator.Ping(ctx)
	cancel()
	if pingErr != nil {
		if cfg.OnRedisError == seqalloc.OnRedisErrorFallbackPostgres {
			log.Printf("WARNING: seq allocator redis is unreachable at startup (%v); OnRedisError=fallback_postgres so sends fall back to the Postgres row allocator until it recovers", pingErr)
		} else {
			_ = allocator.Close()
			return nil, fmt.Errorf("seq allocator redis ping %s: %w (set SeqAllocator.OnRedisError=fallback_postgres to tolerate a Redis outage)", cfg.Redis.Addr, pingErr)
		}
	}

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	warnings := allocator.DurabilityWarnings(ctx)
	cancel()
	for _, warning := range warnings {
		log.Printf("WARNING: seq allocator redis %s: %s", cfg.Redis.Addr, warning)
	}

	log.Printf("messages seq allocator: redis (addr=%s db=%d prefix=%q on_redis_error=%s)",
		cfg.Redis.Addr, cfg.Redis.DB, allocator.KeyPrefix(), cfg.OnRedisError)
	return allocator, nil
}

// logSeqAllocatorBackend is the default-banner counterpart: no extra line is
// printed for postgres, which is the unchanged historical behaviour.
func logSeqAllocatorBackend(cfg seqalloc.Config) {
	if cfg.Backend == seqalloc.BackendPostgres {
		log.Printf("messages seq allocator: postgres (conversation row max_seq + N; unchanged default)")
	}
}
