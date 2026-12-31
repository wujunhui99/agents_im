// Package rediscache holds the minimal Redis surface messages's best-effort caches
// (group member sets, single-chat friendships) need, plus the go-redis adapter.
//
// Keeping it tiny and dependency-free lets both caches be unit-tested with an
// in-memory fake that returns ErrMiss for absent keys, without a Redis server.
package rediscache

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrMiss marks an absent key: a normal cache miss, not a backend failure.
var ErrMiss = errors.New("cache: key not found")

// Store is the minimal Redis surface the caches need.
type Store interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}

// RedisStore adapts *redis.Client to Store. redis.Nil is normalised to ErrMiss so
// a missing key is a silent miss (no error metric) while a real backend failure
// stays an error (counted, then failed open by the caller).
type RedisStore struct {
	client *redis.Client
}

// NewRedisStore wraps an existing client (messages shares one connection pool
// across every cache in the process).
func NewRedisStore(client *redis.Client) *RedisStore {
	if client == nil {
		return nil
	}
	return &RedisStore{client: client}
}

func (s *RedisStore) Get(ctx context.Context, key string) (string, error) {
	value, err := s.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", ErrMiss
		}
		return "", err
	}
	return value, nil
}

func (s *RedisStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.client.Set(ctx, key, value, ttl).Err()
}

func (s *RedisStore) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	return s.client.Del(ctx, keys...).Err()
}

// IsMiss reports whether err is a normal cache miss (absent key).
func IsMiss(err error) bool {
	return errors.Is(err, ErrMiss)
}
