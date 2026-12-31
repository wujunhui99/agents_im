package svc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/redisstore"
)

func TestResolveStorageBackend(t *testing.T) {
	t.Setenv("MESSAGES_STORAGE_BACKEND", "")

	cases := []struct {
		name    string
		backend string
		want    storageBackend
	}{
		{name: "default", backend: "", want: backendPostgres},
		{name: "postgres", backend: "postgres", want: backendPostgres},
		{name: "redis", backend: "redis", want: backendRedis},
		{name: "memory", backend: "memory", want: backendMemory},
		{name: "case-insensitive", backend: " MEMORY ", want: backendMemory},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := resolveStorageBackend(config.StorageConfig{Backend: testCase.backend})
			if err != nil {
				t.Fatalf("resolveStorageBackend(%q): %v", testCase.backend, err)
			}
			if got != testCase.want {
				t.Fatalf("backend = %q, want %q", got, testCase.want)
			}
		})
	}

	if _, err := resolveStorageBackend(config.StorageConfig{Backend: "mysql"}); err == nil {
		t.Fatal("an unknown backend must fail")
	}
}

// TestResolveStorageBackendDiscardGate pins the safety gate: discard is a
// benchmark-only black hole and must never boot without the explicit opt-in.
func TestResolveStorageBackendDiscardGate(t *testing.T) {
	t.Setenv("MESSAGES_STORAGE_BACKEND", "")

	if _, err := resolveStorageBackend(config.StorageConfig{Backend: "discard"}); err == nil {
		t.Fatal("discard without Storage.AllowDiscard must fail to resolve")
	}
	got, err := resolveStorageBackend(config.StorageConfig{Backend: "discard", AllowDiscard: true})
	if err != nil {
		t.Fatalf("discard with AllowDiscard: %v", err)
	}
	if got != backendDiscard {
		t.Fatalf("backend = %q, want %q", got, backendDiscard)
	}
}

func TestResolveStorageBackendEnvOverridesYAML(t *testing.T) {
	t.Setenv("MESSAGES_STORAGE_BACKEND", "memory")
	got, err := resolveStorageBackend(config.StorageConfig{Backend: "postgres"})
	if err != nil {
		t.Fatalf("resolveStorageBackend: %v", err)
	}
	if got != backendMemory {
		t.Fatalf("backend = %q, want memory from the env override", got)
	}
}

func TestResolveStorageRedisConfigFallsBackToCacheRedis(t *testing.T) {
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("AGENTS_IM_REDIS_ADDR", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("AGENTS_IM_REDIS_PASSWORD", "")

	cache := appconfig.RedisConfig{Addr: "redis:6379", Password: "pw", DB: 3}
	resolved, err := resolveStorageRedisConfig(config.StorageRedisConfig{}, cache)
	if err != nil {
		t.Fatalf("resolveStorageRedisConfig(fallback): %v", err)
	}
	if resolved.Addr != "redis:6379" || resolved.Password != "pw" || resolved.DB != 3 {
		t.Fatalf("fallback config = %+v", resolved)
	}

	// The explicit Storage.Redis block wins.
	resolved, err = resolveStorageRedisConfig(config.StorageRedisConfig{
		Addr: "storage-redis:6380", Password: "storage-pw", DB: 5,
	}, cache)
	if err != nil {
		t.Fatalf("resolveStorageRedisConfig(explicit): %v", err)
	}
	if resolved.Addr != "storage-redis:6380" || resolved.Password != "storage-pw" || resolved.DB != 5 {
		t.Fatalf("explicit config = %+v", resolved)
	}

	// No address anywhere is a configuration error (fail loud, no localhost default).
	if _, err := resolveStorageRedisConfig(config.StorageRedisConfig{}, appconfig.RedisConfig{}); err == nil {
		t.Fatal("a redis backend without an address must fail")
	}
}

// TestReadinessChecksRedisBackend pins the /readyz contract for the Redis
// backend: a live Redis reports ready, an unreachable one reports not ready.
func TestReadinessChecksRedisBackend(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewStore(client, "health:test:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	svcCtx := &ServiceContext{
		Storage:        store,
		StorageBackend: string(backendRedis),
	}

	checks := svcCtx.readinessChecks(&http.Request{})
	if len(checks) != 1 || checks[0].Name != "redis_storage" || checks[0].Status != "ready" {
		t.Fatalf("live checks = %+v, want one ready redis_storage", checks)
	}

	server.Close()
	checks = svcCtx.readinessChecks(&http.Request{})
	if len(checks) != 1 || checks[0].Status == "ready" {
		t.Fatalf("dead checks = %+v, want one not-ready check", checks)
	}
}

func TestReadinessChecksInProcessBackends(t *testing.T) {
	for _, backend := range []storageBackend{backendMemory, backendDiscard, backendPostgres} {
		svcCtx := &ServiceContext{StorageBackend: string(backend)}
		checks := svcCtx.readinessChecks(&http.Request{})
		if len(checks) != 1 || checks[0].Status != "ready" {
			t.Fatalf("%s checks = %+v, want ready", backend, checks)
		}
	}
}

// TestProbeMuxExposesMetricsToPrivateCallers pins the observability contract:
// the opt-in probe listener also serves the process's Prometheus registry, but
// only to in-cluster/loopback callers (never through the public ingress).
func TestProbeMuxExposesMetricsToPrivateCallers(t *testing.T) {
	observability.RecordPublicMapCacheHit(observability.PublicMapCacheKindAccount)
	ctx := &ServiceContext{}
	mux := ctx.probeMux()

	private := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	private.RemoteAddr = "10.42.0.7:51234"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, private)
	if rec.Code != http.StatusOK {
		t.Fatalf("private /metrics status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "agents_im_publicmap_cache_hit_total") {
		t.Fatalf("/metrics missing publicmap cache metric:\n%s", body)
	}

	public := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	public.RemoteAddr = "203.0.113.9:51234"
	public.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, public)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public /metrics status = %d, want 404 (metrics must stay private)", rec.Code)
	}
}
