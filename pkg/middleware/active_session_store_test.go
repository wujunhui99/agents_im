package middleware

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestStore(t *testing.T) (*RedisSessionStore, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewRedisSessionStoreWithClient(client), server
}

func testSession(userID, jti, device string, createdAt time.Time) Session {
	return Session{
		UserID:       userID,
		JTI:          jti,
		Device:       device,
		DeviceName:   "macOS · Chrome",
		UserAgent:    "Mozilla/5.0 (Macintosh) Chrome/120",
		IP:           "203.0.113.9",
		AuthProvider: "password",
		CreatedAt:    createdAt,
	}
}

func TestCreateKeepsMultipleSessionsPerUserIndependent(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	// Two logins on the *same* device must coexist (no mutual kick).
	if err := store.Create(ctx, testSession("u1", "jti-1", "macos", now), time.Hour, 0); err != nil {
		t.Fatalf("Create 1: %v", err)
	}
	if err := store.Create(ctx, testSession("u1", "jti-2", "macos", now.Add(time.Second)), time.Hour, 0); err != nil {
		t.Fatalf("Create 2: %v", err)
	}
	for _, jti := range []string{"jti-1", "jti-2"} {
		if err := store.Validate(ctx, "u1", "macos", jti); err != nil {
			t.Fatalf("Validate(%s) = %v, want active", jti, err)
		}
	}
	sessions, err := store.List(ctx, "u1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("List len = %d, want 2", len(sessions))
	}
	// Newest first.
	if sessions[0].JTI != "jti-2" || sessions[1].JTI != "jti-1" {
		t.Fatalf("List order = %q, %q; want jti-2, jti-1", sessions[0].JTI, sessions[1].JTI)
	}
	if sessions[0].DeviceName != "macOS · Chrome" || sessions[0].IP != "203.0.113.9" {
		t.Fatalf("metadata lost: %+v", sessions[0])
	}
}

func TestRevokeOnlyInvalidatesTheTargetSession(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, jti := range []string{"jti-1", "jti-2"} {
		if err := store.Create(ctx, testSession("u1", jti, "macos", now), time.Hour, 0); err != nil {
			t.Fatalf("Create(%s): %v", jti, err)
		}
	}
	if err := store.Revoke(ctx, "u1", "jti-1"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := store.Validate(ctx, "u1", "macos", "jti-1"); err == nil {
		t.Fatal("revoked session still validates")
	}
	if err := store.Validate(ctx, "u1", "macos", "jti-2"); err != nil {
		t.Fatalf("surviving session invalid: %v", err)
	}
}

func TestRevokeRejectsForeignAndUnknownSessions(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	if err := store.Create(ctx, testSession("owner", "jti-owner", "web", time.Now().UTC()), time.Hour, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// A different user must not be able to revoke by id, and must not learn
	// whether the id exists.
	if err := store.Revoke(ctx, "attacker", "jti-owner"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("foreign revoke = %v, want ErrSessionNotFound", err)
	}
	if err := store.Validate(ctx, "owner", "web", "jti-owner"); err != nil {
		t.Fatalf("foreign revoke must not touch the owner session: %v", err)
	}
	if err := store.Revoke(ctx, "owner", "missing"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("unknown revoke = %v, want ErrSessionNotFound", err)
	}
}

func TestRevokeAllKeepsCurrentOnlyWhenAsked(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, jti := range []string{"jti-1", "jti-2", "jti-3"} {
		if err := store.Create(ctx, testSession("u1", jti, "web", now), time.Hour, 0); err != nil {
			t.Fatalf("Create(%s): %v", jti, err)
		}
	}
	revoked, err := store.RevokeAll(ctx, "u1", "jti-2")
	if err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("revoked = %d, want 2", revoked)
	}
	sessions, err := store.List(ctx, "u1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 || sessions[0].JTI != "jti-2" {
		t.Fatalf("kept sessions = %+v, want only jti-2", sessions)
	}

	revoked, err = store.RevokeAll(ctx, "u1", "")
	if err != nil {
		t.Fatalf("RevokeAll(all): %v", err)
	}
	if revoked != 1 {
		t.Fatalf("revoked = %d, want 1", revoked)
	}
	if err := store.Validate(ctx, "u1", "web", "jti-2"); err == nil {
		t.Fatal("session survived RevokeAll without keep")
	}
}

func TestCreateEvictsOldestSessionAndNeverTheNewest(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC()
	for i, jti := range []string{"oldest", "middle", "newest"} {
		session := testSession("u1", jti, "web", base.Add(time.Duration(i)*time.Minute))
		if err := store.Create(ctx, session, time.Hour, 2); err != nil {
			t.Fatalf("Create(%s): %v", jti, err)
		}
	}
	sessions, err := store.List(ctx, "u1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("retained %d sessions, want 2", len(sessions))
	}
	if err := store.Validate(ctx, "u1", "web", "oldest"); err == nil {
		t.Fatal("oldest session should have been evicted")
	}
	if err := store.Validate(ctx, "u1", "web", "newest"); err != nil {
		t.Fatalf("newest session must survive trimming: %v", err)
	}
}

// Tokens issued before per-session records existed only have the legacy
// device -> jti mapping. They must keep working until they expire, and
// logout-all must revoke them too.
func TestLegacySessionStaysValidUntilRevoked(t *testing.T) {
	store, server := newTestStore(t)
	ctx := context.Background()
	server.HSet(legacySessionKey("u1"), "", "legacy-jti")
	if err := store.Validate(ctx, "u1", "", "legacy-jti"); err != nil {
		t.Fatalf("legacy token should validate: %v", err)
	}
	// A new-format login on the same user must not invalidate it.
	if err := store.Create(ctx, testSession("u1", "new-jti", "macos", time.Now().UTC()), time.Hour, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Validate(ctx, "u1", "", "legacy-jti"); err != nil {
		t.Fatalf("legacy token should still validate: %v", err)
	}

	// Individual revoke works on a legacy-only session.
	if err := store.Revoke(ctx, "u1", "legacy-jti"); err != nil {
		t.Fatalf("Revoke legacy: %v", err)
	}
	if err := store.Validate(ctx, "u1", "", "legacy-jti"); err == nil {
		t.Fatal("revoked legacy token still validates")
	}
}

func TestRevokeAllRemovesLegacySessionsToo(t *testing.T) {
	store, server := newTestStore(t)
	ctx := context.Background()
	server.HSet(legacySessionKey("u1"), "", "legacy-a")
	server.HSet(legacySessionKey("u1"), "web", "legacy-b")
	if err := store.Create(ctx, testSession("u1", "new-jti", "macos", time.Now().UTC()), time.Hour, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	revoked, err := store.RevokeAll(ctx, "u1", "")
	if err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	// new-jti + legacy-a + legacy-b (the dual-written macos -> new-jti alias is
	// already counted through the session record).
	if revoked != 3 {
		t.Fatalf("revoked = %d, want 3", revoked)
	}
	for device, jti := range map[string]string{"": "legacy-a", "web": "legacy-b", "macos": "new-jti"} {
		if err := store.Validate(ctx, "u1", device, jti); err == nil {
			t.Fatalf("session %s/%s survived RevokeAll", device, jti)
		}
	}
}

func TestValidateFailsClosedWithoutStore(t *testing.T) {
	store := NewRedisSessionStoreWithClient(nil)
	if err := store.Validate(context.Background(), "u1", "web", "jti"); err == nil {
		t.Fatal("nil client must fail closed")
	}
	if err := store.Create(context.Background(), testSession("u1", "jti", "web", time.Now().UTC()), time.Hour, 0); err == nil {
		t.Fatal("nil client must fail Create")
	}
}

func TestExpiredSessionsAreHiddenAndDoNotConsumeTheBound(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	expired := testSession("u1", "jti-expired", "web", now.Add(-2*time.Hour))
	expired.ExpiresAt = now.Add(-time.Hour)
	if err := store.Create(ctx, expired, time.Hour, 2); err != nil {
		t.Fatalf("Create expired: %v", err)
	}
	for _, jti := range []string{"jti-1", "jti-2"} {
		if err := store.Create(ctx, testSession("u1", jti, "web", now), time.Hour, 2); err != nil {
			t.Fatalf("Create(%s): %v", jti, err)
		}
	}
	sessions, err := store.List(ctx, "u1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("listed %d sessions, want the 2 live ones: %+v", len(sessions), sessions)
	}
	for _, session := range sessions {
		if session.JTI == "jti-expired" {
			t.Fatal("expired session was listed as active")
		}
	}
	// The expired record must not have pushed a live session out of the bound.
	for _, jti := range []string{"jti-1", "jti-2"} {
		if err := store.Validate(ctx, "u1", "web", jti); err != nil {
			t.Fatalf("live session %s was evicted by an expired record: %v", jti, err)
		}
	}
}

func TestCreateKeepsTheLegacyDeviceAliasForPreMigrationReaders(t *testing.T) {
	store, server := newTestStore(t)
	if err := store.Create(context.Background(), testSession("u1", "jti-new", "macos", time.Now().UTC()), time.Hour, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// The Rust wsfanout prototype and pre-migration tokens read this hash.
	if got := server.HGet(legacySessionKey("u1"), "macos"); got != "jti-new" {
		t.Fatalf("legacy alias = %q, want jti-new", got)
	}
}
