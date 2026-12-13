// Session validation cache (issue #704 perf round2).
//
// Every authenticated HTTP request and every WS handshake asks Redis whether the
// token's jti is still the active session for (user, device). That check was ~19%
// of edge-gateway CPU in the 2C4G profile. The answer is stable for seconds at a time,
// so a small bounded positive-only cache removes most of those round trips.
//
// Semantics (deliberately simple, no Pub/Sub):
//   - Only SUCCESSFUL validations are cached. A failed/expired/unknown session is
//     never cached, so a client that presents a bad jti always pays one Redis
//     round trip.
//   - A logout or a kick from another device can therefore be observed up to
//     `TTL` late on instances whose cache still holds the old positive result.
//     The default TTL is 2s and the maximum is 3s (see SessionCacheOptions).
//   - The key includes the jti, so a re-login (new jti) never reuses the old
//     entry; old entries simply expire.
//   - The cache is process-local and bounded (LRU). It is not shared between
//     api-gateway replicas and does not survive a restart.
package auth

import (
	"container/list"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
)

const (
	// DefaultSessionCacheTTL is the default reuse window for a positive jti
	// validation (GATEWAY_SESSION_CACHE_TTL_MS, default 2000).
	DefaultSessionCacheTTL = 2 * time.Second
	// MaxSessionCacheTTL caps the configured window: the cache must never extend
	// the logout/kick stale window beyond 3s.
	MaxSessionCacheTTL = 3 * time.Second
	// DefaultSessionCacheEntries bounds the process-local cache.
	DefaultSessionCacheEntries = 20000
)

// SessionCacheOptions configures the positive-only session validation cache.
// TTL <= 0 disables the cache (the rollback switch); MaxEntries <= 0 uses the
// default bound.
type SessionCacheOptions struct {
	TTL        time.Duration
	MaxEntries int
}

// WithSessionCache returns a copy of the authenticator whose jti validation goes
// through a bounded positive-only cache. It is a no-op when the authenticator has
// no session store (tests/standalone wiring) or TTL <= 0.
func (a *Authenticator) WithSessionCache(opts SessionCacheOptions) *Authenticator {
	if a == nil || a.sessions == nil || opts.TTL <= 0 {
		return a
	}
	ttl := opts.TTL
	if ttl > MaxSessionCacheTTL {
		ttl = MaxSessionCacheTTL
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 {
		maxEntries = DefaultSessionCacheEntries
	}
	cached := *a
	cached.sessions = &cachedSessionStore{
		next:  a.sessions,
		cache: newSessionValidityCache(ttl, maxEntries),
	}
	return &cached
}

// cachedSessionStore decorates a middleware.SessionStore. Create is passed
// through unchanged (a login must keep its old semantics); Validate consults the
// positive cache first and only stores a successful Redis answer.
type cachedSessionStore struct {
	next  middleware.SessionStore
	cache *sessionValidityCache
}

func (s *cachedSessionStore) Create(ctx context.Context, session middleware.Session, ttl time.Duration, maxPerUser int) error {
	return s.next.Create(ctx, session, ttl, maxPerUser)
}

func (s *cachedSessionStore) Validate(ctx context.Context, userID, device, jti string) error {
	key := sessionCacheKey(userID, device, jti)
	if s.cache.get(key) {
		observability.RecordGatewaySessionCache("hit")
		return nil
	}
	observability.RecordGatewaySessionCache("miss")
	if err := s.next.Validate(ctx, userID, device, jti); err != nil {
		// Negative results are intentionally not cached.
		return err
	}
	s.cache.put(key)
	return nil
}

// List and Revoke are not cached: management reads/revocations always hit Redis.
func (s *cachedSessionStore) List(ctx context.Context, userID string) ([]middleware.Session, error) {
	return s.next.List(ctx, userID)
}

func (s *cachedSessionStore) Revoke(ctx context.Context, userID, jti string) error {
	return s.next.Revoke(ctx, userID, jti)
}

func (s *cachedSessionStore) RevokeAll(ctx context.Context, userID, keepJTI string) (int, error) {
	return s.next.RevokeAll(ctx, userID, keepJTI)
}

func sessionCacheKey(userID, device, jti string) string {
	return strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(device) + "\x00" + strings.TrimSpace(jti)
}

// sessionValidityCache is a bounded LRU of positive validations with one TTL for
// every entry. It is safe for concurrent use.
type sessionValidityCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	order   *list.List // front = most recently used
	entries map[string]*list.Element
}

type sessionValidityEntry struct {
	key       string
	expiresAt time.Time
}

func newSessionValidityCache(ttl time.Duration, maxEntries int) *sessionValidityCache {
	return &sessionValidityCache{
		ttl:   ttl,
		max:   maxEntries,
		now:   time.Now,
		order: list.New(),
		// Grown lazily: a mostly-idle gateway should not pay for 20k buckets at
		// startup; the LRU bound keeps the steady-state size finite either way.
		entries: make(map[string]*list.Element),
	}
}

// get reports whether key has a live positive entry and refreshes its LRU
// position.
func (c *sessionValidityCache) get(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return false
	}
	entry := element.Value.(*sessionValidityEntry)
	if !c.now().Before(entry.expiresAt) {
		c.remove(element)
		return false
	}
	c.order.MoveToFront(element)
	return true
}

// put records a positive validation and evicts the least recently used entry
// when the bound is exceeded. Expired entries are dropped lazily on access; the
// LRU bound alone keeps memory finite even under a burst of unique jtis.
func (c *sessionValidityCache) put(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	expiresAt := c.now().Add(c.ttl)
	if element, ok := c.entries[key]; ok {
		element.Value.(*sessionValidityEntry).expiresAt = expiresAt
		c.order.MoveToFront(element)
		return
	}
	element := c.order.PushFront(&sessionValidityEntry{key: key, expiresAt: expiresAt})
	c.entries[key] = element
	for len(c.entries) > c.max {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.remove(oldest)
	}
}

func (c *sessionValidityCache) remove(element *list.Element) {
	entry := element.Value.(*sessionValidityEntry)
	delete(c.entries, entry.key)
	c.order.Remove(element)
}
