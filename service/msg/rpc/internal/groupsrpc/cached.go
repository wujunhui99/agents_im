package groupsrpc

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// errGroupListerNotConfigured mirrors the send path's fail-loud guard: the cached
// lister must be built with the owner groups-rpc client.
var errGroupListerNotConfigured = apperror.Internal("group membership validator is not configured")

// MemberSetCache is the member-set cache the cached lister reads/writes. The
// concrete implementation is internal/membercache.Cache; the interface lives here
// so groupsrpc does not import the cache (and tests can inject a fake).
type MemberSetCache interface {
	// GetMembers returns the cached active member ids, ok=false on a miss.
	GetMembers(ctx context.Context, groupID string) ([]string, bool)
	// SetMembers stores the active member ids; failures are the cache's problem.
	SetMembers(ctx context.Context, groupID string, members []string)
}

// CachedMemberLister memoises ListMembers per group behind the member-set cache
// (issue #704 P0-2). It is a drop-in GroupMemberLister: on a hit it synthesises
// the same response shape from cached user ids, on a miss it calls the owner
// groups-rpc and back-fills the cache.
//
// Authorisation is unchanged: the write path still decides membership from the
// returned member list, so a non-member hitting a warm cache is still rejected
// (the cached list simply does not contain them). Errors are never cached.
type CachedMemberLister struct {
	lister GroupMemberLister
	cache  MemberSetCache
}

// NewCachedMemberLister wraps a lister. A nil cache disables caching.
func NewCachedMemberLister(lister GroupMemberLister, cache MemberSetCache) *CachedMemberLister {
	return &CachedMemberLister{lister: lister, cache: cache}
}

// ListMembers returns the group's active members, served from the cache when
// warm. Cache misses/errors fall through to the owner groups-rpc (fail-open).
func (c *CachedMemberLister) ListMembers(ctx context.Context, req ListMembersRequest) (ListMembersResponse, error) {
	if c.lister == nil {
		return ListMembersResponse{}, errGroupListerNotConfigured
	}
	if c.cache != nil {
		if members, ok := c.cache.GetMembers(ctx, req.GroupID); ok {
			return ListMembersResponse{GroupID: req.GroupID, Members: memberInfosFromIDs(req.GroupID, members)}, nil
		}
	}

	resp, err := c.lister.ListMembers(ctx, req)
	if err != nil {
		return ListMembersResponse{}, err
	}
	if c.cache != nil {
		// Cache only the active member ids: suspended/left members must not be
		// resurrected by a cached copy of the list.
		if ids := ActiveMemberIDs(resp.Members); len(ids) > 0 {
			c.cache.SetMembers(ctx, req.GroupID, ids)
		}
	}
	return resp, nil
}

// ActiveMemberIDs projects member infos onto the ids that count as participants:
// non-empty user id, state empty or "active", de-duplicated and order-preserving.
func ActiveMemberIDs(members []GroupMemberInfo) []string {
	ids := make([]string, 0, len(members))
	seen := make(map[string]struct{}, len(members))
	for _, member := range members {
		if member.State != "" && member.State != "active" {
			continue
		}
		userID := strings.TrimSpace(member.UserID)
		if userID == "" {
			continue
		}
		if _, ok := seen[userID]; ok {
			continue
		}
		seen[userID] = struct{}{}
		ids = append(ids, userID)
	}
	return ids
}

// memberInfosFromIDs rebuilds the ListMembersResponse shape from cached ids. Only
// State is synthesised ("active", matching what ActiveMemberIDs cached); Role is
// not used by the write path's membership decision.
func memberInfosFromIDs(groupID string, ids []string) []GroupMemberInfo {
	members := make([]GroupMemberInfo, 0, len(ids))
	for _, id := range ids {
		members = append(members, GroupMemberInfo{GroupID: groupID, UserID: id, State: "active"})
	}
	return members
}
