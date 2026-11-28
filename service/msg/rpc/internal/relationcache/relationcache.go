// Package relationcache caches the single-chat friendship relation between two
// accounts so SendMessage does not call friends-rpc on every direct message
// (issue #704 P0-3).
//
// Key:   agents_im:relation:{min(userA,userB)}:{max(userA,userB)}
// Value: "1" (friends) / "0" (not friends)
// TTL:   60s — adding a friend becomes sendable within at most one TTL.
//
// The key is order-independent: the same pair maps to one entry no matter who
// sends. Any Redis error is a miss (fail-open to friends-rpc); a blip must never
// reject traffic. Invalidation is TTL-only this round: friends-rpc cannot call
// back into msg-rpc yet, and a positive entry is what matters for latency (a
// stale "not friends" only lasts 60s and only for a pair that just became
// friends).
package relationcache

import (
	"context"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/rediscache"
)

const (
	// DefaultKeyPrefix is the Redis key namespace for the relation cache.
	DefaultKeyPrefix = "agents_im:relation"
	// DefaultTTL is the friendship final-consistency window.
	DefaultTTL = 60 * time.Second
	// MinTTL / MaxTTL bound the configured TTL (issue #704 asks for 60s).
	MinTTL = 30 * time.Second
	MaxTTL = 300 * time.Second

	valueFriend    = "1"
	valueNotFriend = "0"
)

// Cache is a best-effort friendship cache. A nil *Cache is valid and always
// misses, so callers never need to nil-check.
type Cache struct {
	store  rediscache.Store
	prefix string
	ttl    time.Duration
}

// New builds the cache. A nil store yields a disabled cache (every lookup misses).
// ttl <= 0 uses DefaultTTL; values outside [MinTTL, MaxTTL] are clamped.
func New(store rediscache.Store, prefix string, ttl time.Duration) *Cache {
	if store == nil {
		return nil
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = DefaultKeyPrefix
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl < MinTTL {
		ttl = MinTTL
	}
	if ttl > MaxTTL {
		ttl = MaxTTL
	}
	return &Cache{store: store, prefix: prefix, ttl: ttl}
}

// Enabled reports whether the cache has a usable backend.
func (c *Cache) Enabled() bool { return c != nil && c.store != nil }

// TTL exposes the effective entry lifetime.
func (c *Cache) TTL() time.Duration {
	if !c.Enabled() {
		return 0
	}
	return c.ttl
}

// Key returns the order-independent Redis key for one account pair.
func (c *Cache) Key(userA, userB string) string {
	low, high := orderPair(userA, userB)
	return c.prefix + ":" + low + ":" + high
}

// Get returns the cached friendship. ok is false on a miss (absent key, unknown
// payload, or any Redis error — the error path is fail-open, only counted and
// logged).
func (c *Cache) Get(ctx context.Context, userA, userB string) (friends bool, ok bool) {
	if !c.Enabled() {
		return false, false
	}
	low, high := orderPair(userA, userB)
	if low == "" || high == "" {
		return false, false
	}
	raw, err := c.store.Get(ctx, c.Key(userA, userB))
	if err != nil {
		if !rediscache.IsMiss(err) {
			observability.RecordRelationCache("error")
			logx.WithContext(ctx).Errorf("relation cache: get pair=%q/%q failed, falling back to friends-rpc: %v", low, high, err)
		}
		return false, false
	}
	switch strings.TrimSpace(raw) {
	case valueFriend:
		observability.RecordRelationCache("hit")
		return true, true
	case valueNotFriend:
		observability.RecordRelationCache("hit")
		return false, true
	default:
		observability.RecordRelationCache("error")
		logx.WithContext(ctx).Errorf("relation cache: unexpected value %q for pair=%q/%q, falling back to friends-rpc", raw, low, high)
		return false, false
	}
}

// Set caches the friendship of one pair. Failures are logged and counted only.
func (c *Cache) Set(ctx context.Context, userA, userB string, friends bool) {
	if !c.Enabled() {
		return
	}
	low, high := orderPair(userA, userB)
	if low == "" || high == "" {
		return
	}
	value := valueNotFriend
	if friends {
		value = valueFriend
	}
	if err := c.store.Set(ctx, c.Key(userA, userB), value, c.ttl); err != nil {
		observability.RecordRelationCache("error")
		logx.WithContext(ctx).Errorf("relation cache: set pair=%q/%q failed: %v", low, high, err)
	}
}

// Invalidate drops one pair's cached relation. Not wired this round (no
// friends-domain hook yet); TTL is the invalidation mechanism. Exported so the
// hook stays a one-line change.
func (c *Cache) Invalidate(ctx context.Context, userA, userB string) {
	if !c.Enabled() {
		return
	}
	low, high := orderPair(userA, userB)
	if low == "" || high == "" {
		return
	}
	if err := c.store.Del(ctx, c.Key(userA, userB)); err != nil {
		logx.WithContext(ctx).Errorf("relation cache: invalidate pair=%q/%q failed: %v", low, high, err)
	}
}

// orderPair normalises an account pair to (lexicographically smaller, larger), so
// both directions of a conversation share one cache entry.
func orderPair(userA, userB string) (string, string) {
	a := strings.TrimSpace(userA)
	b := strings.TrimSpace(userB)
	if a == "" || b == "" {
		return "", ""
	}
	if a <= b {
		return a, b
	}
	return b, a
}
