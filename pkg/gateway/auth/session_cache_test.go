package auth

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/middleware"
)

// countingSessionStore is the Redis stand-in: it records how often Validate
// actually left the process.
type countingSessionStore struct {
	mu     sync.Mutex
	active map[string]middleware.Session
	calls  int
	delay  time.Duration
}

func newCountingSessionStore() *countingSessionStore {
	return &countingSessionStore{active: map[string]middleware.Session{}}
}

func (s *countingSessionStore) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[session.UserID+"\x00"+session.JTI] = session
	return nil
}

func (s *countingSessionStore) Validate(_ context.Context, userID, device, jti string) error {
	s.mu.Lock()
	s.calls++
	delay := s.delay
	_, active := s.active[userID+"\x00"+jti]
	s.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if !active {
		return apperror.Unauthenticated("token session is not active")
	}
	return nil
}

func (s *countingSessionStore) List(_ context.Context, userID string) ([]middleware.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *countingSessionStore) Revoke(_ context.Context, userID, jti string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + "\x00" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *countingSessionStore) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	revoked := 0
	for key, session := range s.active {
		if session.UserID != userID || session.JTI == keepJTI {
			continue
		}
		delete(s.active, key)
		revoked++
	}
	return revoked, nil
}

func (s *countingSessionStore) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func newCachedAuthenticator(t *testing.T, store *countingSessionStore, opts SessionCacheOptions) (*Authenticator, *cachedSessionStore) {
	t.Helper()
	authenticator := New(testAuthConfig(), store).WithSessionCache(opts)
	cached, ok := authenticator.sessions.(*cachedSessionStore)
	if !ok {
		t.Fatalf("session store = %T, want *cachedSessionStore", authenticator.sessions)
	}
	return authenticator, cached
}

func TestSessionCacheHitSkipsRedis(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	if err := store.Create(ctx, middleware.Session{UserID: "usr_cache_1", Device: "web", JTI: "jti_1"}, time.Hour, 0); err != nil {
		t.Fatalf("set active: %v", err)
	}
	authenticator, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: time.Minute})

	for i := 0; i < 5; i++ {
		if err := authenticator.ValidateSession(ctx, "usr_cache_1", "web", "jti_1"); err != nil {
			t.Fatalf("ValidateSession #%d: %v", i, err)
		}
	}
	if got := store.callCount(); got != 1 {
		t.Fatalf("redis Validate calls = %d, want 1 (first miss caches the positive result)", got)
	}
	cached.cache.mu.Lock()
	entries := len(cached.cache.entries)
	cached.cache.mu.Unlock()
	if entries != 1 {
		t.Fatalf("cache entries = %d, want 1", entries)
	}
}

func TestSessionCacheExpiryFallsBackToRedis(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	if err := store.Create(ctx, middleware.Session{UserID: "usr_cache_2", Device: "ios", JTI: "jti_2"}, time.Hour, 0); err != nil {
		t.Fatalf("set active: %v", err)
	}
	authenticator, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: 30 * time.Millisecond})
	now := time.Unix(1_800_000_000, 0)
	cached.cache.now = func() time.Time { return now }

	if err := authenticator.ValidateSession(ctx, "usr_cache_2", "ios", "jti_2"); err != nil {
		t.Fatalf("first validate: %v", err)
	}
	if err := authenticator.ValidateSession(ctx, "usr_cache_2", "ios", "jti_2"); err != nil {
		t.Fatalf("cached validate: %v", err)
	}
	if got := store.callCount(); got != 1 {
		t.Fatalf("redis Validate calls = %d, want 1 before expiry", got)
	}

	now = now.Add(31 * time.Millisecond)
	if err := authenticator.ValidateSession(ctx, "usr_cache_2", "ios", "jti_2"); err != nil {
		t.Fatalf("validate after expiry: %v", err)
	}
	if got := store.callCount(); got != 2 {
		t.Fatalf("redis Validate calls = %d, want 2 after TTL expiry", got)
	}
}

func TestSessionCacheDoesNotCacheNegativeResult(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	// The store has no active jti, so every validation fails.
	authenticator, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: time.Minute})

	for i := 0; i < 3; i++ {
		if err := authenticator.ValidateSession(ctx, "usr_cache_3", "web", "jti_missing"); err == nil {
			t.Fatal("stale session was accepted")
		}
	}
	if got := store.callCount(); got != 3 {
		t.Fatalf("redis Validate calls = %d, want 3 (negatives are never cached)", got)
	}
	cached.cache.mu.Lock()
	entries := len(cached.cache.entries)
	cached.cache.mu.Unlock()
	if entries != 0 {
		t.Fatalf("cache entries = %d, want 0", entries)
	}
}

func TestSessionCacheConcurrentValidation(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	store.delay = time.Millisecond // widen the miss window on purpose
	if err := store.Create(ctx, middleware.Session{UserID: "usr_cache_4", Device: "web", JTI: "jti_4"}, time.Hour, 0); err != nil {
		t.Fatalf("set active: %v", err)
	}
	authenticator, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: time.Minute})

	const goroutines = 64
	var wait sync.WaitGroup
	wait.Add(goroutines)
	errs := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wait.Done()
			if err := authenticator.ValidateSession(ctx, "usr_cache_4", "web", "jti_4"); err != nil {
				errs <- err
			}
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent ValidateSession: %v", err)
	}
	if got := store.callCount(); got < 1 {
		t.Fatalf("redis Validate calls = %d, want at least 1", got)
	}
	cached.cache.mu.Lock()
	entries := len(cached.cache.entries)
	cached.cache.mu.Unlock()
	if entries != 1 {
		t.Fatalf("cache entries = %d, want 1 (same key, concurrent puts do not duplicate)", entries)
	}
}

func TestSessionCacheBoundedLRU(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	authenticator, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: time.Minute, MaxEntries: 2})
	for i := 0; i < 3; i++ {
		user := fmt.Sprintf("usr_cache_%d", i)
		jti := fmt.Sprintf("jti_%d", i)
		if err := store.Create(ctx, middleware.Session{UserID: user, Device: "web", JTI: jti}, time.Hour, 0); err != nil {
			t.Fatalf("set active %s: %v", user, err)
		}
		if err := authenticator.ValidateSession(ctx, user, "web", jti); err != nil {
			t.Fatalf("validate %s: %v", user, err)
		}
	}
	cached.cache.mu.Lock()
	entries := len(cached.cache.entries)
	cached.cache.mu.Unlock()
	if entries != 2 {
		t.Fatalf("cache entries = %d, want the 2-entry bound", entries)
	}
	// The first key was evicted, so it must go back to the store.
	before := store.callCount()
	if err := authenticator.ValidateSession(ctx, "usr_cache_0", "web", "jti_0"); err != nil {
		t.Fatalf("validate evicted key: %v", err)
	}
	if got := store.callCount(); got != before+1 {
		t.Fatalf("redis Validate calls = %d, want %d after eviction", got, before+1)
	}
}

func TestSessionCacheTTLIsCapped(t *testing.T) {
	store := newCountingSessionStore()
	_, cached := newCachedAuthenticator(t, store, SessionCacheOptions{TTL: time.Hour})
	if cached.cache.ttl != MaxSessionCacheTTL {
		t.Fatalf("cache ttl = %s, want cap %s", cached.cache.ttl, MaxSessionCacheTTL)
	}
}

func TestSessionCacheDisabledWithZeroTTL(t *testing.T) {
	ctx := context.Background()
	store := newCountingSessionStore()
	if err := store.Create(ctx, middleware.Session{UserID: "usr_cache_5", Device: "web", JTI: "jti_5"}, time.Hour, 0); err != nil {
		t.Fatalf("set active: %v", err)
	}
	authenticator := New(testAuthConfig(), store).WithSessionCache(SessionCacheOptions{TTL: 0})
	if _, ok := authenticator.sessions.(*cachedSessionStore); ok {
		t.Fatal("TTL=0 must keep the plain session store (cache disabled)")
	}
	for i := 0; i < 2; i++ {
		if err := authenticator.ValidateSession(ctx, "usr_cache_5", "web", "jti_5"); err != nil {
			t.Fatalf("ValidateSession #%d: %v", i, err)
		}
	}
	if got := store.callCount(); got != 2 {
		t.Fatalf("redis Validate calls = %d, want 2 with the cache disabled", got)
	}
}
