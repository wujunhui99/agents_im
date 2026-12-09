package passkey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/go-webauthn/webauthn/webauthn"

	commonconfig "github.com/wujunhui99/agents_im/pkg/config"
)

// ceremonyPurpose 是 ceremony 的用途，注册与登录不能互相替代。
type ceremonyPurpose string

const (
	ceremonyPurposeRegistration ceremonyPurpose = "registration"
	ceremonyPurposeLogin        ceremonyPurpose = "login"
)

// storedCeremony 是 Redis 里的短期 ceremony 记录。challenge 只存在这里，客户端
// 只拿到 challenge（WebAuthn options 必需）和不可猜测的 ceremony_id。
type storedCeremony struct {
	Purpose   ceremonyPurpose      `json:"purpose"`
	AccountID string               `json:"account_id,omitempty"`
	Session   webauthn.SessionData `json:"session"`
}

// CeremonyStore 是 challenge/ceremony 的服务端存储。Take 必须是一次性原子消费。
type CeremonyStore interface {
	Put(ctx context.Context, id string, ceremony storedCeremony, ttl time.Duration) error
	Take(ctx context.Context, id string) (*storedCeremony, error)
}

// Limiter 是固定窗口限流器（begin/finish 防滥用）。Allow 返回 false 表示超限。
type Limiter interface {
	Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error)
}

// ErrCeremonyNotFound 表示 ceremony 不存在、已过期或已被消费（重放）。
var ErrCeremonyNotFound = errors.New("passkey ceremony not found or already consumed")

// NewRedisCeremonyStore 构造 Redis ceremony 存储。rpID 进入 key 前缀，避免多环境
// 共用 Redis 实例时互相消费 challenge。
func NewRedisCeremonyStore(redisCfg commonconfig.RedisConfig, rpID string) CeremonyStore {
	addr := strings.TrimSpace(redisCfg.Addr)
	if addr == "" {
		addr = "localhost:6379"
	}
	return &redisCeremonyStore{
		client: redis.NewClient(&redis.Options{Addr: addr, Password: redisCfg.Password, DB: redisCfg.DB}),
		prefix: "agents_im:passkey:" + rpID + ":ceremony:",
	}
}

type redisCeremonyStore struct {
	client *redis.Client
	prefix string
}

// takeAndDeleteScript 原子地 GET + DEL，保证一个 ceremony 只能被消费一次；即使两个
// finish 并发，也只有一个能拿到 session。
var takeAndDeleteScript = redis.NewScript(`
local value = redis.call('GET', KEYS[1])
if value then
  redis.call('DEL', KEYS[1])
end
return value
`)

func (s *redisCeremonyStore) Put(ctx context.Context, id string, ceremony storedCeremony, ttl time.Duration) error {
	payload, err := json.Marshal(ceremony)
	if err != nil {
		return fmt.Errorf("encode passkey ceremony: %w", err)
	}
	return s.client.Set(ctx, s.prefix+id, payload, ttl).Err()
}

func (s *redisCeremonyStore) Take(ctx context.Context, id string) (*storedCeremony, error) {
	value, err := takeAndDeleteScript.Run(ctx, s.client, []string{s.prefix + id}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrCeremonyNotFound
	}
	if err != nil {
		return nil, err
	}
	payload, ok := value.(string)
	if !ok || payload == "" {
		return nil, ErrCeremonyNotFound
	}
	var ceremony storedCeremony
	if err := json.Unmarshal([]byte(payload), &ceremony); err != nil {
		return nil, ErrCeremonyNotFound
	}
	return &ceremony, nil
}

// NewRedisLimiter 构造 Redis 固定窗口限流器。
func NewRedisLimiter(redisCfg commonconfig.RedisConfig, rpID string) Limiter {
	addr := strings.TrimSpace(redisCfg.Addr)
	if addr == "" {
		addr = "localhost:6379"
	}
	return &redisLimiter{
		client: redis.NewClient(&redis.Options{Addr: addr, Password: redisCfg.Password, DB: redisCfg.DB}),
		prefix: "agents_im:passkey:" + rpID + ":rl:",
	}
}

type redisLimiter struct {
	client *redis.Client
	prefix string
}

// incrWithWindowScript 在第一次计数时设置窗口过期，避免 INCR 与 EXPIRE 分开执行时
// 因进程崩溃留下永久计数。
var incrWithWindowScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return count
`)

func (l *redisLimiter) Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error) {
	if limit <= 0 || window <= 0 {
		return true, nil
	}
	count, err := incrWithWindowScript.Run(ctx, l.client,
		[]string{l.prefix + key}, window.Milliseconds()).Int64()
	if err != nil {
		return false, err
	}
	return count <= limit, nil
}
