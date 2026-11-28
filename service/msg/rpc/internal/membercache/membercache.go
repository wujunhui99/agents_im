// Package membercache caches a group's active member id set in Redis so the
// messages write path does not pay one groups-rpc ListMembers round trip on
// every SendMessage (issue #704 P0-2).
//
// Why the cache stores the member *set* and not a per-(group,user) boolean:
// SendMessage needs more than "is the sender a member" — it needs the full
// participant list to fan out user_conversation_states rows and the gateway push
// recipients. A boolean-only cache would still require the RPC on every send to
// rebuild that list, so the RPC would never actually be avoided. Caching the set
// answers membership (contains) and yields the participants from one GET. The
// cache key is therefore the per-group member-set key named in #704
// (`agents_im:group_members:{group_id}`, the "按成员集合" variant).
//
// Consistency: entries expire after a 30–60s TTL (default 45s). A membership
// change in the groups domain is visible to the messages write path within at
// most one TTL — a removed member can keep sending for up to 45s. The cache is
// best-effort: any Redis error is a miss (fail-open to groups-rpc), never a
// rejection, because refusing every message when Redis blips is far worse than
// one extra RPC.
package membercache

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/rediscache"
)

const (
	// DefaultKeyPrefix is the Redis key namespace for the member-set cache.
	DefaultKeyPrefix = "agents_im:group_members"
	// DefaultTTL is the final-consistency window for membership changes.
	DefaultTTL = 45 * time.Second
	// MinTTL / MaxTTL bound the configured TTL (issue #704 asks for 30–60s).
	MinTTL = 30 * time.Second
	MaxTTL = 60 * time.Second
)

// entry is the cached member-set payload (JSON so the format is inspectable with
// redis-cli and can grow fields without breaking readers).
type entry struct {
	Members []string `json:"members"`
}

// Cache is a best-effort group member-set cache. A nil *Cache is a valid value
// and always misses, so callers never need to nil-check.
type Cache struct {
	store  rediscache.Store
	prefix string
	ttl    time.Duration
}

// New builds a cache. A nil store yields a disabled cache (every lookup misses).
// prefix == "" uses DefaultKeyPrefix; ttl <= 0 uses DefaultTTL and values outside
// [MinTTL, MaxTTL] are clamped so a bad yaml value cannot pin stale membership
// for long (or defeat the cache entirely).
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

// Key returns the Redis key holding the member set of one group.
func (c *Cache) Key(groupID string) string {
	return c.prefix + ":" + strings.TrimSpace(groupID)
}

// TTL exposes the effective entry lifetime.
func (c *Cache) TTL() time.Duration {
	if !c.Enabled() {
		return 0
	}
	return c.ttl
}

// GetMembers returns the cached active member ids of a group. ok is false on a
// miss (absent key, malformed payload, or any Redis error — the error path is
// fail-open, only counted and logged).
func (c *Cache) GetMembers(ctx context.Context, groupID string) (members []string, ok bool) {
	if !c.Enabled() {
		return nil, false
	}
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, false
	}
	raw, err := c.store.Get(ctx, c.Key(groupID))
	if err != nil {
		if !rediscache.IsMiss(err) {
			observability.RecordGroupMemberCache("error")
			logx.WithContext(ctx).Errorf("group member cache: get group_id=%q failed, falling back to groups-rpc: %v", groupID, err)
		}
		return nil, false
	}
	var cached entry
	if err := json.Unmarshal([]byte(raw), &cached); err != nil {
		observability.RecordGroupMemberCache("error")
		logx.WithContext(ctx).Errorf("group member cache: decode group_id=%q failed, falling back to groups-rpc: %v", groupID, err)
		return nil, false
	}
	if len(cached.Members) == 0 {
		// Never trust an empty set: it would reject every sender in the group.
		return nil, false
	}
	observability.RecordGroupMemberCache("hit")
	return cached.Members, true
}

// SetMembers caches the active member ids of a group. Failures are logged and
// counted only: the send path already has what it needs from the RPC.
func (c *Cache) SetMembers(ctx context.Context, groupID string, members []string) {
	if !c.Enabled() || len(members) == 0 {
		return
	}
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return
	}
	encoded, err := json.Marshal(entry{Members: members})
	if err != nil {
		observability.RecordGroupMemberCache("error")
		return
	}
	if err := c.store.Set(ctx, c.Key(groupID), string(encoded), c.ttl); err != nil {
		observability.RecordGroupMemberCache("error")
		logx.WithContext(ctx).Errorf("group member cache: set group_id=%q failed: %v", groupID, err)
	}
}

// Invalidate drops one group's cached member set. Not wired into this round (the
// groups domain cannot call msg-rpc yet); TTL is the invalidation mechanism until
// that hook exists. Kept exported so the hook is a one-line change.
func (c *Cache) Invalidate(ctx context.Context, groupID string) {
	if !c.Enabled() {
		return
	}
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return
	}
	if err := c.store.Del(ctx, c.Key(groupID)); err != nil {
		logx.WithContext(ctx).Errorf("group member cache: invalidate group_id=%q failed: %v", groupID, err)
	}
}
