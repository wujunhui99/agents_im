package svc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/discard"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/memory"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/postgres"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/redisstore"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/messages/internal/stateapply"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
)

// storageBackend is the resolved Storage.Backend value.
type storageBackend string

const (
	backendPostgres storageBackend = "postgres"
	backendRedis    storageBackend = "redis"
	backendMemory   storageBackend = "memory"
	backendDiscard  storageBackend = "discard"
)

// resolveStorageBackend reads MESSAGES_STORAGE_BACKEND (env overrides yaml) and
// validates the selection. An empty value keeps the historical Postgres path.
// The discard backend is a benchmark-only black hole and refuses to resolve
// unless Storage.AllowDiscard is explicitly true.
func resolveStorageBackend(cfg config.StorageConfig) (storageBackend, error) {
	raw := strings.TrimSpace(os.Getenv("MESSAGES_STORAGE_BACKEND"))
	if raw == "" {
		raw = strings.TrimSpace(cfg.Backend)
	}
	switch strings.ToLower(raw) {
	case "", string(backendPostgres):
		return backendPostgres, nil
	case string(backendRedis):
		return backendRedis, nil
	case string(backendMemory):
		return backendMemory, nil
	case string(backendDiscard):
		if !cfg.AllowDiscard {
			return "", fmt.Errorf("Storage.Backend=discard is benchmark-only and requires Storage.AllowDiscard=true (env MESSAGES_STORAGE_ALLOW_DISCARD)")
		}
		return backendDiscard, nil
	default:
		return "", fmt.Errorf("Storage.Backend %q is not supported (want postgres|redis|memory|discard)", raw)
	}
}

// buildStorage constructs the selected backend and its deferred-state applier.
// The Postgres path keeps the existing stateapply adapter; every other backend
// is itself the pipeline StateApplier (its Append already keeps the conversation
// watermark, and ApplyBatch materialises the per-user state rows).
func buildStorage(
	backend storageBackend,
	cfg config.StorageConfig,
	cacheRedis appconfig.RedisConfig,
	messages msgmodel.MessagesModel,
	threads msgmodel.ConversationThreadsModel,
	states msgmodel.UserConversationStatesModel,
	batcher *writebatch.Batcher,
	registrar memory.PublicIDRegistrar,
) (port.Store, pipeline.StateApplier, *redis.Client, error) {
	switch backend {
	case backendPostgres:
		store := postgres.NewStore(messages, threads, states, batcher)
		return store, stateapply.New(messages, threads, states), nil, nil
	case backendMemory:
		store := memory.NewStore(memory.WithPublicIDRegistrar(registrar))
		return store, store, nil, nil
	case backendDiscard:
		store := discard.NewStore(discard.Config{})
		return store, store, nil, nil
	case backendRedis:
		resolved, err := resolveStorageRedisConfig(cfg.Redis, cacheRedis)
		if err != nil {
			return nil, nil, nil, err
		}
		client := redis.NewClient(&redis.Options{
			Addr:     resolved.Addr,
			Password: resolved.Password,
			DB:       resolved.DB,
			// The storage backend is on the write critical path; size the pool
			// like the cache/async client instead of go-zero's 10×GOMAXPROCS.
			PoolSize:     128,
			MinIdleConns: 16,
		})
		store, err := redisstore.NewStore(client, cfg.Redis.KeyPrefix)
		if err != nil {
			_ = client.Close()
			return nil, nil, nil, err
		}
		return store, store, client, nil
	default:
		return nil, nil, nil, fmt.Errorf("unsupported storage backend %q", backend)
	}
}

// resolveStorageRedisConfig merges the Storage.Redis block with the cache Redis
// block/env so a deployment that already sets REDIS_ADDR needs no new config.
func resolveStorageRedisConfig(storage config.StorageRedisConfig, cache appconfig.RedisConfig) (appconfig.RedisConfig, error) {
	resolved := appconfig.RedisConfig{
		Addr: firstNonEmpty(
			strings.TrimSpace(os.ExpandEnv(storage.Addr)),
			strings.TrimSpace(cache.Addr),
			strings.TrimSpace(os.Getenv("REDIS_ADDR")),
			strings.TrimSpace(os.Getenv("AGENTS_IM_REDIS_ADDR")),
		),
		Password: firstNonEmpty(
			storage.Password,
			cache.Password,
			os.Getenv("REDIS_PASSWORD"),
			os.Getenv("AGENTS_IM_REDIS_PASSWORD"),
		),
		DB: storage.DB,
	}
	if resolved.DB == 0 {
		resolved.DB = cache.DB
	}
	if resolved.Addr == "" {
		return appconfig.RedisConfig{}, errors.New("Storage.Backend=redis requires Storage.Redis.Addr (or CacheRedis/REDIS_ADDR)")
	}
	return resolved, nil
}

// logStorageBackend is the startup banner. It is deliberately explicit: a
// benchmark run must be able to tell from the first lines which store is live.
func logStorageBackend(backend storageBackend, cfg config.StorageConfig) {
	switch backend {
	case backendRedis:
		log.Printf("messages storage backend: redis (prefix=%q); data is durable only as far as Redis persistence/eviction allows",
			redisstore.NormalizeKeyPrefix(cfg.Redis.KeyPrefix))
	case backendMemory:
		log.Printf("WARNING: messages storage backend: memory (single instance, NOT durable; benchmarks/tests only)")
	case backendDiscard:
		log.Printf("WARNING: messages storage backend: discard (messages are NOT persisted; benchmark write-path upper bound only)")
	default:
		log.Printf("messages storage backend: postgres")
	}
}

// startProbeServer starts the optional /healthz + /readyz HTTP listener. An empty
// Probe.ListenOn keeps the service's historical pure-gRPC shape.
func (c *ServiceContext) startProbeServer() error {
	listenOn := strings.TrimSpace(c.Config.Probe.ListenOn)
	if listenOn == "" {
		return nil
	}
	mux := c.probeMux()
	listener, err := net.Listen("tcp", listenOn)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	c.ProbeServer = server
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("messages probe server: %v", serveErr)
		}
	}()
	log.Printf("messages probe server listening on %s", listenOn)
	return nil
}

// probeMux is the opt-in HTTP surface: liveness, readiness and the process's
// Prometheus registry. /metrics goes through PrivateMetricsHandler (in-cluster
// callers only), matching api-gateway/mcp-gateway: the public ingress must not
// expose it. Caching hit/miss for public-id enrichment is only observable here.
func (c *ServiceContext) probeMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health.LivenessHandler("messages"))
	mux.HandleFunc("GET /readyz", health.ReadinessHandler("messages", c.readinessChecks))
	mux.HandleFunc("GET /metrics", observability.PrivateMetricsHandler())
	return mux
}

// readinessChecks is the /readyz dependency report. The storage check is
// backend-specific: a Redis backend pings Redis, the in-process backends are
// always ready (they have no external dependency). When the Redis seq allocator
// is enabled it is reported too: required (fail-closed) by default, optional
// when OnRedisError=fallback_postgres, because then a send still succeeds
// through the conversation-row allocator.
func (c *ServiceContext) readinessChecks(_ *http.Request) []health.Check {
	checks := c.storageReadinessChecks()
	if c.seqAllocator != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := c.seqAllocator.Ping(ctx)
		cancel()
		if err != nil {
			if c.seqAllocatorFallback {
				checks = append(checks, health.OptionalComponentCheck("seq_allocator_redis", false, err.Error()))
			} else {
				checks = append(checks, health.ComponentCheck("seq_allocator_redis", false, err.Error()))
			}
		} else {
			checks = append(checks, health.ComponentCheck("seq_allocator_redis", true, "ping ok"))
		}
	}
	return checks
}

// storageReadinessChecks is the storage half of /readyz.
func (c *ServiceContext) storageReadinessChecks() []health.Check {
	switch storageBackend(c.StorageBackend) {
	case backendRedis:
		pinger, ok := c.Storage.(interface{ Ping(context.Context) error })
		if !ok || pinger == nil {
			return []health.Check{health.ComponentCheck("redis_storage", false, "redis storage is not configured")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := pinger.Ping(ctx); err != nil {
			return []health.Check{health.ComponentCheck("redis_storage", false, err.Error())}
		}
		return []health.Check{health.ComponentCheck("redis_storage", true, "ping ok")}
	case backendMemory:
		return []health.Check{health.ComponentCheck("storage", true, "memory backend (single instance)")}
	case backendDiscard:
		return []health.Check{health.ComponentCheck("storage", true, "discard backend (no persistence)")}
	default:
		return []health.Check{health.ComponentCheck("storage", true, "postgres backend")}
	}
}
