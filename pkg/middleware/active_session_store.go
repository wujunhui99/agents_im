package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/useragent"
)

// SessionStore keeps the login sessions of an account.
//
// Layout (all keys are per user, and every session is an independent jti):
//
//	auth_sessions:{userID}       HASH jti -> JSON session record (device, IP, UA, times)
//	auth_session_seen:{userID}   HASH jti -> unix ms of the last authenticated request
//	user_active_sessions:{userID} HASH device_type -> jti   (LEGACY, read-only fallback)
//
// Sessions are independent: a new login never revokes another session, and two
// sessions may share the same device_type. `Validate` accepts a token when its
// jti is an active record, so revoking one session (or every session) actually
// invalidates the corresponding JWTs on the next request.
//
// The legacy hash is still written on Create and still read as a fallback so
// tokens issued before this store existed keep working until they expire
// (AccessExpire, 24h by default), and so the Rust wsfanout prototype (which
// reads HGET user_active_sessions:{user} {device}) keeps connecting. It is not
// merged into the listing: legacy records carry no device name or timestamps.
type SessionStore interface {
	// Create records a new session. maxPerUser bounds the retained sessions
	// (0 uses DefaultMaxSessionsPerUser); the oldest session is evicted and the
	// session being created is never evicted.
	Create(ctx context.Context, session Session, ttl time.Duration, maxPerUser int) error
	// Validate succeeds only while jti is an active session of userID.
	Validate(ctx context.Context, userID, device, jti string) error
	// List returns the active sessions of userID, newest first.
	List(ctx context.Context, userID string) ([]Session, error)
	// Revoke deletes one session of userID. ErrSessionNotFound is returned when
	// the jti does not belong to userID (including a jti owned by someone else).
	Revoke(ctx context.Context, userID, jti string) error
	// RevokeAll deletes every session of userID except keepJTI (when non-empty)
	// and returns how many sessions were revoked.
	RevokeAll(ctx context.Context, userID, keepJTI string) (int, error)
}

// ErrSessionNotFound reports a jti that is not an active session of the user.
// Handlers map it to 404 so a caller cannot probe other users' session ids.
var ErrSessionNotFound = errors.New("session not found")

const (
	// Key prefixes. The legacy prefix is intentionally the pre-existing one.
	sessionKeyPrefix       = "auth_sessions"
	legacySessionKeyPrefix = "user_active_sessions"

	// DefaultMaxSessionsPerUser is the retained-session bound when the caller
	// does not configure one.
	DefaultMaxSessionsPerUser = 20

	// lastSeenTouchInterval throttles the in-process last-seen writes so the
	// hot validation path does not add a Redis write per request.
	lastSeenTouchInterval = 5 * time.Minute
	// lastSeenTTL bounds the auxiliary last-seen hash. A session that outlives
	// it simply loses its last_seen_at precision until the next request.
	lastSeenTTL = 24 * time.Hour
)

// Session is one login session/device record. Times are UTC.
type Session struct {
	UserID       string
	JTI          string
	Device       string
	DeviceName   string
	UserAgent    string
	IP           string
	AuthProvider string
	CreatedAt    time.Time
	LastSeenAt   time.Time
	// ExpiresAt is the JWT deadline. Expired records are hidden from List and
	// evicted first by the retention bound. Zero falls back to CreatedAt+ttl.
	ExpiresAt time.Time
}

// sessionRecord is the JSON stored in Redis. Only data that is safe to show to
// the owning user is persisted; tokens and secrets never are.
type sessionRecord struct {
	JTI          string    `json:"jti"`
	Device       string    `json:"device,omitempty"`
	DeviceName   string    `json:"device_name,omitempty"`
	UserAgent    string    `json:"user_agent,omitempty"`
	IP           string    `json:"ip,omitempty"`
	AuthProvider string    `json:"auth_provider,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
}

func sessionKey(userID string) string {
	return fmt.Sprintf("%s:%s", sessionKeyPrefix, strings.TrimSpace(userID))
}

func sessionSeenKey(userID string) string {
	return fmt.Sprintf("%s:%s", "auth_session_seen", strings.TrimSpace(userID))
}

func legacySessionKey(userID string) string {
	return fmt.Sprintf("%s:%s", legacySessionKeyPrefix, strings.TrimSpace(userID))
}

// RedisSessionStore is the production go-redis/v9 backed SessionStore.
type RedisSessionStore struct {
	client *redis.Client

	// seenMu guards lastSeen: jti -> last time this process wrote last_seen_at.
	seenMu   sync.Mutex
	lastSeen map[string]time.Time
}

// NewRedisSessionStore builds a store from the shared RedisConfig (same client
// family as pkg/presence, so the YAML stays Addr/Password/DB).
func NewRedisSessionStore(cfg config.RedisConfig) *RedisSessionStore {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = config.DefaultRedisConfig().Addr
	}
	return NewRedisSessionStoreWithClient(redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	}))
}

func NewRedisSessionStoreWithClient(client *redis.Client) *RedisSessionStore {
	return &RedisSessionStore{
		client:   client,
		lastSeen: make(map[string]time.Time),
	}
}

func (s *RedisSessionStore) Close() error {
	if s.client == nil {
		return nil
	}
	return s.client.Close()
}

func (s *RedisSessionStore) Create(ctx context.Context, session Session, ttl time.Duration, maxPerUser int) error {
	if s.client == nil {
		return apperror.Internal("auth session store is required")
	}
	session = normalizeSession(session)
	if session.UserID == "" || session.JTI == "" {
		return apperror.InvalidArgument("user_id and jti are required")
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if maxPerUser <= 0 {
		maxPerUser = DefaultMaxSessionsPerUser
	}
	record, err := json.Marshal(sessionRecord{
		JTI:          session.JTI,
		Device:       session.Device,
		DeviceName:   session.DeviceName,
		UserAgent:    session.UserAgent,
		IP:           session.IP,
		AuthProvider: session.AuthProvider,
		CreatedAt:    session.CreatedAt,
		ExpiresAt:    sessionExpiry(session, ttl),
	})
	if err != nil {
		return apperror.Internal("encode session failed")
	}

	key := sessionKey(session.UserID)
	// Write the new independent session record.
	if err := s.client.HSet(ctx, key, session.JTI, record).Err(); err != nil {
		return apperror.Internal("write active session failed")
	}
	if err := s.client.Expire(ctx, key, ttl).Err(); err != nil {
		return apperror.Internal("write active session failed")
	}
	// Keep the legacy device -> newest jti alias for pre-existing tokens and the
	// Rust wsfanout prototype. It is only a hint; validation uses the record above.
	legacyKey := legacySessionKey(session.UserID)
	Device := session.Device
	if Device == "" {
		Device = "web"
	}
	if err := s.client.HSet(ctx, legacyKey, Device, session.JTI).Err(); err != nil {
		return apperror.Internal("write active session failed")
	}
	if err := s.client.Expire(ctx, legacyKey, ttl).Err(); err != nil {
		return apperror.Internal("write active session failed")
	}

	return s.trim(ctx, session.UserID, maxPerUser, session.JTI)
}

// trim enforces the per-user session bound, evicting the oldest records first.
// The session that was just created is never evicted. It is best-effort: a
// concurrent login can briefly leave one extra record behind.
func (s *RedisSessionStore) trim(ctx context.Context, userID string, maxPerUser int, keepJTI string) error {
	key := sessionKey(userID)
	legacyKey := legacySessionKey(userID)
	fields, err := s.client.HGetAll(ctx, key).Result()
	if err != nil {
		return apperror.Internal("read active session failed")
	}
	records := make([]Session, 0, len(fields))
	for jti, raw := range fields {
		record, ok := decodeSession(jti, raw)
		if !ok {
			// Drop records we cannot parse rather than letting them occupy a slot.
			if jti != keepJTI {
				_ = s.client.HDel(ctx, key, jti).Err()
			}
			continue
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			// JWT iat has second precision; keep ties deterministic.
			return records[i].JTI < records[j].JTI
		}
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})
	now := time.Now().UTC()
	// Expired records never occupy a retention slot.
	active := 0
	for _, record := range records {
		if record.JTI == keepJTI || !sessionExpired(record, now) {
			active++
		}
	}
	for _, record := range records {
		if record.JTI == keepJTI {
			continue
		}
		expired := sessionExpired(record, now)
		if !expired && active <= maxPerUser {
			continue
		}
		if err := s.client.HDel(ctx, key, record.JTI).Err(); err != nil {
			return apperror.Internal("trim active sessions failed")
		}
		_ = s.client.HDel(ctx, sessionSeenKey(userID), record.JTI).Err()
		s.removeLegacyAlias(ctx, legacyKey, record.JTI)
		if !expired {
			active--
		}
	}
	return nil
}

func (s *RedisSessionStore) Validate(ctx context.Context, userID, device, jti string) error {
	if s.client == nil {
		return apperror.Internal("auth session store is required")
	}
	userID = strings.TrimSpace(userID)
	jti = strings.TrimSpace(jti)
	if userID == "" || jti == "" {
		return apperror.Unauthenticated("token session is not active")
	}
	active, err := s.client.HExists(ctx, sessionKey(userID), jti).Result()
	if err != nil {
		return apperror.Internal("read active session failed")
	}
	if active {
		s.touchLastSeen(ctx, userID, jti)
		return nil
	}
	// Legacy fallback: tokens issued before per-session records existed are
	// still mirrored as device -> jti. Missing/mismatched entries are rejected.
	legacy, err := s.client.HGet(ctx, legacySessionKey(userID), strings.TrimSpace(device)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return apperror.Unauthenticated("token session is not active")
		}
		return apperror.Internal("read active session failed")
	}
	if strings.TrimSpace(legacy) != jti {
		return apperror.Unauthenticated("token session is not active")
	}
	return nil
}

func (s *RedisSessionStore) List(ctx context.Context, userID string) ([]Session, error) {
	if s.client == nil {
		return nil, apperror.Internal("auth session store is required")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, apperror.InvalidArgument("user_id is required")
	}
	fields, err := s.client.HGetAll(ctx, sessionKey(userID)).Result()
	if err != nil {
		return nil, apperror.Internal("read active sessions failed")
	}
	seen, err := s.client.HGetAll(ctx, sessionSeenKey(userID)).Result()
	if err != nil {
		return nil, apperror.Internal("read active sessions failed")
	}
	sessions := make([]Session, 0, len(fields))
	now := time.Now().UTC()
	for jti, raw := range fields {
		record, ok := decodeSession(jti, raw)
		if !ok {
			continue
		}
		if sessionExpired(record, now) {
			// The JWT is already past its deadline; do not present it as an
			// active session. The record is left for trim to collect.
			continue
		}
		record.UserID = userID
		if millis, ok := parseUnixMillis(seen[jti]); ok {
			if lastSeen := time.UnixMilli(millis).UTC(); lastSeen.After(record.LastSeenAt) {
				record.LastSeenAt = lastSeen
			}
		}
		sessions = append(sessions, record)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].CreatedAt.Equal(sessions[j].CreatedAt) {
			return sessions[i].JTI < sessions[j].JTI
		}
		return sessions[i].CreatedAt.After(sessions[j].CreatedAt)
	})
	return sessions, nil
}

func (s *RedisSessionStore) Revoke(ctx context.Context, userID, jti string) error {
	if s.client == nil {
		return apperror.Internal("auth session store is required")
	}
	userID = strings.TrimSpace(userID)
	jti = strings.TrimSpace(jti)
	if userID == "" {
		return apperror.InvalidArgument("user_id is required")
	}
	if jti == "" {
		return apperror.InvalidArgument("session id is required")
	}
	fields, err := s.client.HGetAll(ctx, sessionKey(userID)).Result()
	if err != nil {
		return apperror.Internal("read active session failed")
	}
	_, hasRecord := fields[jti]
	legacyFields, err := s.client.HGetAll(ctx, legacySessionKey(userID)).Result()
	if err != nil {
		return apperror.Internal("read active session failed")
	}
	legacyMatches := legacyFieldsFor(legacyFields, jti)
	if !hasRecord && len(legacyMatches) == 0 {
		return ErrSessionNotFound
	}
	pipe := s.client.TxPipeline()
	pipe.HDel(ctx, sessionKey(userID), jti)
	pipe.HDel(ctx, sessionSeenKey(userID), jti)
	for _, field := range legacyMatches {
		pipe.HDel(ctx, legacySessionKey(userID), field)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return apperror.Internal("revoke session failed")
	}
	return nil
}

func (s *RedisSessionStore) RevokeAll(ctx context.Context, userID, keepJTI string) (int, error) {
	if s.client == nil {
		return 0, apperror.Internal("auth session store is required")
	}
	userID = strings.TrimSpace(userID)
	keepJTI = strings.TrimSpace(keepJTI)
	if userID == "" {
		return 0, apperror.InvalidArgument("user_id is required")
	}
	fields, err := s.client.HGetAll(ctx, sessionKey(userID)).Result()
	if err != nil {
		return 0, apperror.Internal("read active sessions failed")
	}
	legacyFields, err := s.client.HGetAll(ctx, legacySessionKey(userID)).Result()
	if err != nil {
		return 0, apperror.Internal("read active sessions failed")
	}

	revoked := 0
	pipe := s.client.TxPipeline()
	for jti := range fields {
		if jti == keepJTI {
			continue
		}
		pipe.HDel(ctx, sessionKey(userID), jti)
		pipe.HDel(ctx, sessionSeenKey(userID), jti)
		revoked++
	}
	for field, jti := range legacyFields {
		if keepJTI != "" && strings.TrimSpace(jti) == keepJTI {
			continue
		}
		pipe.HDel(ctx, legacySessionKey(userID), field)
		// A dual-written legacy alias points at a session already counted above.
		if _, counted := fields[strings.TrimSpace(jti)]; !counted {
			revoked++
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, apperror.Internal("revoke sessions failed")
	}
	return revoked, nil
}

// touchLastSeen records authenticated activity for a session, throttled per
// process to at most one write per lastSeenTouchInterval. Failures are ignored:
// last_seen_at is display-only and must never break authentication.
func (s *RedisSessionStore) touchLastSeen(ctx context.Context, userID, jti string) {
	key := userID + "\x00" + jti
	now := time.Now()
	s.seenMu.Lock()
	if last, ok := s.lastSeen[key]; ok && now.Sub(last) < lastSeenTouchInterval {
		s.seenMu.Unlock()
		return
	}
	if len(s.lastSeen) > 4096 {
		for entry, last := range s.lastSeen {
			if now.Sub(last) > lastSeenTouchInterval {
				delete(s.lastSeen, entry)
			}
		}
	}
	s.lastSeen[key] = now
	s.seenMu.Unlock()

	_ = s.client.HSet(ctx, sessionSeenKey(userID), jti, now.UTC().UnixMilli()).Err()
	_ = s.client.Expire(ctx, sessionSeenKey(userID), lastSeenTTL).Err()
}

func (s *RedisSessionStore) removeLegacyAlias(ctx context.Context, legacyKey, jti string) {
	fields, err := s.client.HGetAll(ctx, legacyKey).Result()
	if err != nil {
		return
	}
	for field, value := range fields {
		if strings.TrimSpace(value) == jti {
			_ = s.client.HDel(ctx, legacyKey, field).Err()
		}
	}
}

func normalizeSession(session Session) Session {
	session.UserID = strings.TrimSpace(session.UserID)
	session.JTI = strings.TrimSpace(session.JTI)
	session.Device = truncateRunes(strings.TrimSpace(session.Device), 32)
	session.DeviceName = truncateRunes(strings.TrimSpace(session.DeviceName), 64)
	session.UserAgent = useragent.RawUserAgent(session.UserAgent)
	session.IP = truncateRunes(strings.TrimSpace(session.IP), 64)
	session.AuthProvider = truncateRunes(strings.TrimSpace(session.AuthProvider), 32)
	if session.CreatedAt.IsZero() {
		session.CreatedAt = time.Now().UTC()
	} else {
		session.CreatedAt = session.CreatedAt.UTC()
	}
	if session.LastSeenAt.IsZero() || session.LastSeenAt.Before(session.CreatedAt) {
		session.LastSeenAt = session.CreatedAt
	} else {
		session.LastSeenAt = session.LastSeenAt.UTC()
	}
	return session
}

func decodeSession(jti, raw string) (Session, bool) {
	var record sessionRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return Session{}, false
	}
	if strings.TrimSpace(record.JTI) == "" {
		record.JTI = strings.TrimSpace(jti)
	}
	if record.JTI == "" || record.CreatedAt.IsZero() {
		return Session{}, false
	}
	return Session{
		JTI:          strings.TrimSpace(record.JTI),
		Device:       strings.TrimSpace(record.Device),
		DeviceName:   strings.TrimSpace(record.DeviceName),
		UserAgent:    strings.TrimSpace(record.UserAgent),
		IP:           strings.TrimSpace(record.IP),
		AuthProvider: strings.TrimSpace(record.AuthProvider),
		CreatedAt:    record.CreatedAt.UTC(),
		LastSeenAt:   record.CreatedAt.UTC(),
		ExpiresAt:    record.ExpiresAt.UTC(),
	}, true
}

// sessionExpiry falls back to CreatedAt+ttl when the caller did not provide the
// JWT deadline.
func sessionExpiry(session Session, ttl time.Duration) time.Time {
	if !session.ExpiresAt.IsZero() {
		return session.ExpiresAt.UTC()
	}
	return session.CreatedAt.Add(ttl).UTC()
}

func sessionExpired(record Session, now time.Time) bool {
	return !record.ExpiresAt.IsZero() && !now.Before(record.ExpiresAt)
}

func legacyFieldsFor(fields map[string]string, jti string) []string {
	matches := make([]string, 0, 1)
	for field, value := range fields {
		if strings.TrimSpace(value) == jti {
			matches = append(matches, field)
		}
	}
	return matches
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if limit <= 0 || len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func parseUnixMillis(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	millis, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return millis, true
}
