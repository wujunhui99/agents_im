// Token revocation cache for the stateless MCP gateway.
//
// Every MCP request validates the oauth_tokens row so /oauth/revoke can take
// effect before the JWT expires. That is a PostgreSQL round-trip on the hot path:
// a PG hiccup turns every MCP call into a 503. CachedRevocationChecker puts a
// bounded, TTL'd cache in front of it so a token's state is reused for at most
// TTLMillis (default 30s). The trade-off is explicit: a revoke is visible on this
// gateway within TTLMillis, not instantly.
package auth

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// DefaultTokenCacheTTL is the production revocation staleness bound.
	DefaultTokenCacheTTL = 30 * time.Second
	// DefaultTokenCacheMaxEntries bounds memory: one small entry per access token.
	DefaultTokenCacheMaxEntries = 10000
)

// CachedRevocationChecker is a TTL + LRU cache in front of another
// RevocationChecker (in production *store.Postgres).
//
// Semantics:
//   - a fresh cache hit returns the cached allow/deny without touching the store;
//   - a miss (or an expired entry) queries the store and caches the result,
//     including denials, so a revoked token is rejected locally afterwards;
//   - a store error is never cached and is returned as-is (fail closed);
//   - a non-positive ttl disables the cache (the config rollback switch).
type CachedRevocationChecker struct {
	next       RevocationChecker
	ttl        time.Duration
	maxEntries int
	disabled   bool
	now        func() time.Time

	mu      sync.Mutex
	lru     *list.List
	entries map[string]*list.Element
}

type tokenCacheEntry struct {
	hash      string
	active    bool
	expiresAt time.Time
}

// NewCachedRevocationChecker wraps next. A nil next or a non-positive ttl keeps
// the checker as a pass-through, which is also the config rollback path.
func NewCachedRevocationChecker(next RevocationChecker, ttl time.Duration, maxEntries int) *CachedRevocationChecker {
	if maxEntries <= 0 {
		maxEntries = DefaultTokenCacheMaxEntries
	}
	return &CachedRevocationChecker{
		next:       next,
		ttl:        ttl,
		maxEntries: maxEntries,
		disabled:   next == nil || ttl <= 0,
		now:        time.Now,
		lru:        list.New(),
		entries:    make(map[string]*list.Element),
	}
}

// IsAccessTokenActive answers from the cache when a fresh entry exists, and
// otherwise asks the upstream checker once and caches the answer.
func (c *CachedRevocationChecker) IsAccessTokenActive(ctx context.Context, tokenHash string) (bool, error) {
	if c == nil || c.disabled {
		if c == nil || c.next == nil {
			return false, errors.New("mcp-gateway: no token revocation checker configured")
		}
		return c.next.IsAccessTokenActive(ctx, tokenHash)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := c.now()

	c.mu.Lock()
	if element, ok := c.entries[tokenHash]; ok {
		entry := element.Value.(*tokenCacheEntry)
		if now.Before(entry.expiresAt) {
			c.lru.MoveToFront(element)
			active := entry.active
			c.mu.Unlock()
			return active, nil
		}
		c.removeLocked(element)
	}
	c.mu.Unlock()

	active, err := c.next.IsAccessTokenActive(ctx, tokenHash)
	if err != nil {
		return false, err
	}
	c.store(tokenHash, active, now)
	return active, nil
}

func (c *CachedRevocationChecker) store(tokenHash string, active bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if element, ok := c.entries[tokenHash]; ok {
		entry := element.Value.(*tokenCacheEntry)
		entry.active = active
		entry.expiresAt = now.Add(c.ttl)
		c.lru.MoveToFront(element)
		return
	}
	c.purgeExpiredLocked(now)
	for len(c.entries) >= c.maxEntries {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.removeLocked(oldest)
	}
	entry := &tokenCacheEntry{hash: tokenHash, active: active, expiresAt: now.Add(c.ttl)}
	c.entries[tokenHash] = c.lru.PushFront(entry)
}

// purgeExpiredLocked drops every stale entry. Entries are LRU-ordered, not
// expiry-ordered, so this is a full scan; it only runs when a new token is
// cached, i.e. on a store miss, and the map is bounded by maxEntries.
func (c *CachedRevocationChecker) purgeExpiredLocked(now time.Time) {
	for element := c.lru.Back(); element != nil; {
		previous := element.Prev()
		if !now.Before(element.Value.(*tokenCacheEntry).expiresAt) {
			c.removeLocked(element)
		}
		element = previous
	}
}

func (c *CachedRevocationChecker) removeLocked(element *list.Element) {
	entry := element.Value.(*tokenCacheEntry)
	delete(c.entries, entry.hash)
	c.lru.Remove(element)
}

// Len reports the number of cached tokens (tests / future metrics).
func (c *CachedRevocationChecker) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
