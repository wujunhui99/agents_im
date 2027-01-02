package github

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
)

const (
	// StateTTL bounds one browser login attempt (authorization start → SPA exchange).
	StateTTL = 5 * time.Minute
	// LoginCodeTTL is kept for the legacy one-time login-code store surface;
	// the SPA exchange flow returns the auth JSON directly.
	LoginCodeTTL = 60 * time.Second

	stateKeyPrefix     = "agtim:oauth:github:state:"
	loginCodeKeyPrefix = "agtim:oauth:github:login:"
)

// StateStore keeps one-time OAuth login state and one-time login codes. Consume
// operations must be atomic (get-and-delete) so a replayed state/code fails.
// GitHub does not need a nonce or PKCE verifier, so the state value itself is
// the only server-side half of the flow.
type StateData struct {
	// ReturnOrigin is the validated web origin (main web or mail web) whose
	// completion page receives the one-time login code (issue #730).
	ReturnOrigin string `json:"return_origin,omitempty"`
	// Attribution is the sanitized first-touch signup attribution captured at
	// login start. It is used only when this login creates a new human account.
	Attribution signupattr.Attribution `json:"attribution,omitempty"`
}

type StateStore interface {
	PutState(ctx context.Context, state string, data StateData, ttl time.Duration) error
	ConsumeState(ctx context.Context, state string) (StateData, bool, error)

	PutLoginCode(ctx context.Context, code string, payload []byte, ttl time.Duration) error
	ConsumeLoginCode(ctx context.Context, code string) ([]byte, bool, error)
}

// RedisStateStore is the production StateStore.
type RedisStateStore struct {
	client *redis.Client
}

// NewRedisStateStore wraps a Redis client.
func NewRedisStateStore(client *redis.Client) *RedisStateStore {
	return &RedisStateStore{client: client}
}

func (s *RedisStateStore) PutState(ctx context.Context, state string, data StateData, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return errors.New("github oauth: redis client is required")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("github oauth: encode login state: %w", err)
	}
	if err := s.client.Set(ctx, stateKeyPrefix+state, raw, ttl).Err(); err != nil {
		return fmt.Errorf("github oauth: store login state: %w", err)
	}
	return nil
}

func (s *RedisStateStore) ConsumeState(ctx context.Context, state string) (StateData, bool, error) {
	if s == nil || s.client == nil {
		return StateData{}, false, errors.New("github oauth: redis client is required")
	}
	raw, err := s.client.GetDel(ctx, stateKeyPrefix+state).Bytes()
	if errors.Is(err, redis.Nil) {
		return StateData{}, false, nil
	}
	if err != nil {
		return StateData{}, false, fmt.Errorf("github oauth: consume login state: %w", err)
	}
	var data StateData
	if err := json.Unmarshal(raw, &data); err != nil {
		return StateData{}, false, fmt.Errorf("github oauth: decode login state: %w", err)
	}
	return data, true, nil
}

func (s *RedisStateStore) PutLoginCode(ctx context.Context, code string, payload []byte, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return errors.New("github oauth: redis client is required")
	}
	if err := s.client.Set(ctx, loginCodeKeyPrefix+code, payload, ttl).Err(); err != nil {
		return fmt.Errorf("github oauth: store login code: %w", err)
	}
	return nil
}

func (s *RedisStateStore) ConsumeLoginCode(ctx context.Context, code string) ([]byte, bool, error) {
	if s == nil || s.client == nil {
		return nil, false, errors.New("github oauth: redis client is required")
	}
	raw, err := s.client.GetDel(ctx, loginCodeKeyPrefix+code).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("github oauth: consume login code: %w", err)
	}
	return raw, true, nil
}

// NewState returns a 256-bit URL-safe random value for the OAuth state parameter.
func NewState() (string, error) {
	return randomURLSafe(32)
}

// NewLoginCode returns a 256-bit URL-safe one-time SPA exchange code.
func NewLoginCode() (string, error) {
	return randomURLSafe(32)
}

func randomURLSafe(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("github oauth: generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
