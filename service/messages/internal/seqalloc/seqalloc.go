// Package seqalloc allocates per-conversation message seq ranges from a shared
// Redis counter (issue #704 方案 B).
//
// With the default "postgres" backend the write path keeps using the
// conversation_threads row: `update ... set max_seq = max_seq + N returning
// max_seq` serialises every batch of one conversation on that row lock. With
// "redis" the range comes from
//
//	seq_upper = INCRBY <KeyPrefix><conversation_id> N
//	first     = seq_upper - N + 1
//
// which is atomic across every messages instance, so concurrent replicas never
// hand out the same seq. The cost is holes: INCRBY cannot be rolled back when
// the message INSERT later fails (rolling it back would allow a concurrent
// writer to reuse the numbers), so a failed batch abandons its range. That is
// exactly the same trade-off the Postgres seq-segment path already accepts
// (see writebatch), but here it is permanent and per failure.
//
// Durability is the operator's responsibility: the counters MUST survive Redis
// restarts (AOF or an equivalent managed-Redis persistence). A flushed seq
// keyspace restarts every conversation at 1 and would duplicate seqs that are
// already in Postgres. DurabilityWarnings reports the two settings that make
// this likely (appendonly off / an eviction maxmemory-policy); callers log
// them at startup. Cleanup removes every key under the configured prefix.
package seqalloc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"
)

const (
	// BackendPostgres keeps the historical conversation-row allocation.
	BackendPostgres = "postgres"
	// BackendRedis allocates from the shared Redis INCRBY counter.
	BackendRedis = "redis"

	// OnRedisErrorFail fails the send when Redis cannot allocate (fail-closed,
	// the default).
	OnRedisErrorFail = "fail"
	// OnRedisErrorFallbackPostgres falls back to the conversation-row allocator
	// for that batch. The message is still persisted; only the seq source
	// changes, so the seq stream may jump to a Postgres-allocated range.
	OnRedisErrorFallbackPostgres = "fallback_postgres"

	// DefaultKeyPrefix namespaces every seq counter.
	DefaultKeyPrefix = "agents_im:seq:"
)

// syncAtLeastScript raises a counter to at least ARGV[1]. It is used by the
// write path's fallback_postgres mode: after a Postgres-allocated range the
// Redis counter MUST NOT be able to hand out a seq at or below that range
// later, otherwise a recovered Redis would reuse an already-written seq (the
// messages (conversation_id, seq) unique constraint would reject it, wedging
// the conversation). Raising is monotonic and idempotent.
var syncAtLeastScript = redis.NewScript(`
local cur = tonumber(redis.call('GET', KEYS[1]) or '0')
if cur == nil then
  return redis.error_reply('seq counter is not an integer')
end
local want = tonumber(ARGV[1])
if cur < want then
  redis.call('SET', KEYS[1], ARGV[1])
  return want
end
return cur
`)

// RedisConfig is the seq counter's connection + key namespace.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	// KeyPrefix is prepended to the conversation id. Every instance that serves
	// the same Postgres database must share it; a benchmark run should use its
	// own prefix so Cleanup cannot touch production counters.
	KeyPrefix string
}

// Config is the resolved SeqAllocator block.
type Config struct {
	Backend string
	Redis   RedisConfig
	// OnRedisError is "fail" (default) or "fallback_postgres".
	OnRedisError string
}

// Normalize fills defaults and validates the selection. It never dials Redis.
func (c Config) Normalize() (Config, error) {
	out := c
	out.Backend = strings.ToLower(strings.TrimSpace(out.Backend))
	if out.Backend == "" {
		out.Backend = BackendPostgres
	}
	switch out.Backend {
	case BackendPostgres, BackendRedis:
	default:
		return Config{}, fmt.Errorf("SeqAllocator.Backend %q is not supported (want postgres|redis)", c.Backend)
	}

	out.OnRedisError = strings.ToLower(strings.TrimSpace(out.OnRedisError))
	if out.OnRedisError == "" {
		out.OnRedisError = OnRedisErrorFail
	}
	switch out.OnRedisError {
	case OnRedisErrorFail, OnRedisErrorFallbackPostgres:
	default:
		return Config{}, fmt.Errorf("SeqAllocator.OnRedisError %q is not supported (want fail|fallback_postgres)", c.OnRedisError)
	}

	out.Redis.KeyPrefix = NormalizeKeyPrefix(out.Redis.KeyPrefix)
	out.Redis.Addr = strings.TrimSpace(out.Redis.Addr)
	out.Redis.Password = strings.TrimSpace(out.Redis.Password)
	if out.Backend == BackendRedis && out.Redis.Addr == "" {
		return Config{}, errors.New("SeqAllocator.Backend=redis requires SeqAllocator.Redis.Addr (or CacheRedis/REDIS_ADDR)")
	}
	return out, nil
}

// NormalizeKeyPrefix trims the configured prefix and guarantees a trailing ':'
// so "agents_im:seq" and "agents_im:seq:" produce the same namespace.
func NormalizeKeyPrefix(raw string) string {
	prefix := strings.TrimSpace(raw)
	if prefix == "" {
		return DefaultKeyPrefix
	}
	if !strings.HasSuffix(prefix, ":") {
		prefix += ":"
	}
	return prefix
}

// Redis is the INCRBY seq allocator. It is safe for concurrent use.
type Redis struct {
	client *redis.Client
	prefix string
}

// NewRedis dials nothing yet (go-redis connects lazily); it validates the
// address so a missing Addr fails at startup instead of on the first send.
func NewRedis(cfg RedisConfig) (*Redis, error) {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		return nil, errors.New("redis seq allocator requires an address")
	}
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Password,
		DB:       cfg.DB,
		// The allocator is on the write critical path; size the pool like the
		// cache/async clients instead of go-zero's default 10×GOMAXPROCS.
		PoolSize:     128,
		MinIdleConns: 16,
	})
	return NewRedisWithClient(client, cfg.KeyPrefix)
}

// NewRedisWithClient wraps an existing client (tests, or a process that already
// owns a suitable pool). The allocator takes ownership and closes it.
func NewRedisWithClient(client *redis.Client, keyPrefix string) (*Redis, error) {
	if client == nil {
		return nil, errors.New("redis seq allocator requires a client")
	}
	return &Redis{client: client, prefix: NormalizeKeyPrefix(keyPrefix)}, nil
}

// Allocate reserves count consecutive seqs for one conversation and returns the
// FIRST seq of the range. Redis INCRBY is atomic, so concurrent callers (other
// goroutines, other messages replicas) always receive disjoint ranges.
//
// The range is consumed even if the caller's write transaction later rolls
// back: INCRBY has no rollback, and a Lua "decrement on failure" would let a
// concurrent writer hand the same numbers out twice.
func (r *Redis) Allocate(ctx context.Context, conversationID string, count int) (int64, error) {
	if r == nil || r.client == nil {
		return 0, errors.New("redis seq allocator is not configured")
	}
	if strings.TrimSpace(conversationID) == "" {
		return 0, errors.New("seq allocation requires a conversation id")
	}
	if count <= 0 {
		return 0, fmt.Errorf("seq allocation count must be positive, got %d", count)
	}
	upper, err := r.client.IncrBy(ctx, r.Key(conversationID), int64(count)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis INCRBY %s: %w", r.Key(conversationID), err)
	}
	return upper - int64(count) + 1, nil
}

// SyncAtLeast raises the conversation's counter to at least seq and returns the
// resulting counter. It never moves the counter backwards. The write path calls
// it after a fallback_postgres allocation so a recovered Redis cannot reissue a
// seq that Postgres already allocated; if this call fails the batch must fail
// rather than risk a duplicate.
func (r *Redis) SyncAtLeast(ctx context.Context, conversationID string, seq int64) error {
	if r == nil || r.client == nil {
		return errors.New("redis seq allocator is not configured")
	}
	if strings.TrimSpace(conversationID) == "" {
		return errors.New("seq counter sync requires a conversation id")
	}
	if seq < 0 {
		return fmt.Errorf("seq counter sync value must be non-negative, got %d", seq)
	}
	if seq == 0 {
		return nil
	}
	if _, err := syncAtLeastScript.Run(ctx, r.client, []string{r.Key(conversationID)}, seq).Result(); err != nil {
		return fmt.Errorf("redis SET-if-greater %s: %w", r.Key(conversationID), err)
	}
	return nil
}

// Key returns the counter key of one conversation.
func (r *Redis) Key(conversationID string) string {
	return r.prefix + conversationID
}

// KeyPrefix returns the normalised namespace (for cleanup tooling and logs).
func (r *Redis) KeyPrefix() string { return r.prefix }

// Client exposes the underlying client for readiness checks.
func (r *Redis) Client() *redis.Client { return r.client }

// Ping reports whether the counter store is reachable (startup check and
// /readyz).
func (r *Redis) Ping(ctx context.Context) error {
	if r == nil || r.client == nil {
		return errors.New("redis seq allocator is not configured")
	}
	return r.client.Ping(ctx).Err()
}

// DurabilityWarnings reports Redis settings that would break the seq
// invariant if the instance loses its data:
//
//   - appendonly=no: a restart can drop the counters and restart conversations
//     at 1, duplicating seqs already written to Postgres;
//   - a maxmemory-policy other than noeviction: the counters are evictable and
//     would silently restart the same way.
//
// CONFIG may be unavailable (managed Redis, ACLs). That is not an error: the
// caller logs whatever it can read and the operational requirement stays in the
// docs.
func (r *Redis) DurabilityWarnings(ctx context.Context) []string {
	if r == nil || r.client == nil {
		return nil
	}
	var warnings []string
	if values, err := r.client.ConfigGet(ctx, "appendonly").Result(); err == nil {
		if strings.EqualFold(strings.TrimSpace(values["appendonly"]), "no") {
			warnings = append(warnings, "appendonly=no: seq counters do not survive a Redis restart (a flushed counter reuses seqs already written to Postgres)")
		}
	}
	if values, err := r.client.ConfigGet(ctx, "maxmemory-policy").Result(); err == nil {
		policy := strings.TrimSpace(values["maxmemory-policy"])
		if policy != "" && !strings.EqualFold(policy, "noeviction") {
			warnings = append(warnings, fmt.Sprintf("maxmemory-policy=%s: seq counters are evictable (an evicted counter reuses seqs already written to Postgres)", policy))
		}
	}
	return warnings
}

// Cleanup deletes every counter under the configured prefix with SCAN + DEL.
// It returns the number of deleted keys. Benchmark runs should always call it
// with their own prefix; deleting a live namespace resets seq allocation.
func (r *Redis) Cleanup(ctx context.Context) (int64, error) {
	if r == nil || r.client == nil {
		return 0, errors.New("redis seq allocator is not configured")
	}
	var deleted int64
	cursor := uint64(0)
	for {
		keys, next, err := r.client.Scan(ctx, cursor, r.prefix+"*", 500).Result()
		if err != nil {
			return deleted, fmt.Errorf("redis SCAN %s*: %w", r.prefix, err)
		}
		if len(keys) > 0 {
			removed, err := r.client.Del(ctx, keys...).Result()
			if err != nil {
				return deleted, fmt.Errorf("redis DEL %d seq keys: %w", len(keys), err)
			}
			deleted += removed
		}
		cursor = next
		if cursor == 0 {
			return deleted, nil
		}
	}
}

// Close releases the underlying connection pool.
func (r *Redis) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}
