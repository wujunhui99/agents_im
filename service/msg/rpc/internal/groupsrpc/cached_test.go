package groupsrpc

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// countingLister wraps a ListMembers answer and counts RPCs.
type countingLister struct {
	mu      sync.Mutex
	members []GroupMemberInfo
	err     error
	calls   int
}

func (l *countingLister) ListMembers(_ context.Context, req ListMembersRequest) (ListMembersResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.err != nil {
		return ListMembersResponse{}, l.err
	}
	return ListMembersResponse{GroupID: req.GroupID, Members: l.members}, nil
}

func (l *countingLister) callCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

// fakeMemberCache is an in-memory MemberSetCache.
type fakeMemberCache struct {
	mu        sync.Mutex
	sets      map[string][]string
	setsCalls int
}

func newFakeMemberCache() *fakeMemberCache {
	return &fakeMemberCache{sets: map[string][]string{}}
}

func (c *fakeMemberCache) GetMembers(_ context.Context, groupID string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	members, ok := c.sets[groupID]
	if !ok {
		return nil, false
	}
	return append([]string(nil), members...), true
}

func (c *fakeMemberCache) SetMembers(_ context.Context, groupID string, members []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setsCalls++
	c.sets[groupID] = append([]string(nil), members...)
}

func (c *fakeMemberCache) setCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setsCalls
}

func TestCachedListerAvoidsRepeatedRPC(t *testing.T) {
	lister := &countingLister{members: []GroupMemberInfo{
		{UserID: "usr_alice", State: "active"},
		{UserID: "usr_bob", State: "active"},
		{UserID: "usr_gone", State: "left"},
	}}
	cache := newFakeMemberCache()
	cached := NewCachedMemberLister(lister, cache)
	ctx := context.Background()

	first, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1", RequesterUserID: "usr_alice"})
	if err != nil {
		t.Fatalf("first ListMembers: %v", err)
	}
	if len(first.Members) != 3 {
		t.Fatalf("first response must be the raw RPC answer (3 members), got %d", len(first.Members))
	}
	if got := lister.callCount(); got != 1 {
		t.Fatalf("rpc calls = %d, want 1", got)
	}
	// Only active members are cached.
	if got := cache.sets["grp_1"]; len(got) != 2 || got[0] != "usr_alice" || got[1] != "usr_bob" {
		t.Fatalf("cached members = %v, want [usr_alice usr_bob]", got)
	}

	for i := 0; i < 5; i++ {
		second, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1", RequesterUserID: "usr_alice"})
		if err != nil {
			t.Fatalf("cached ListMembers: %v", err)
		}
		if len(second.Members) != 2 {
			t.Fatalf("cached response must contain the 2 active members, got %d", len(second.Members))
		}
	}
	if got := lister.callCount(); got != 1 {
		t.Fatalf("rpc calls after warm reads = %d, want 1", got)
	}
	if got := cache.setCount(); got != 1 {
		t.Fatalf("cache writes = %d, want 1", got)
	}
}

// TestCachedListerStillRejectsNonMember is the authorisation guard: a warm cache
// must not let a stranger through (the cached set simply lacks them).
func TestCachedListerStillRejectsNonMember(t *testing.T) {
	lister := &countingLister{members: []GroupMemberInfo{{UserID: "usr_alice", State: "active"}}}
	cache := newFakeMemberCache()
	cached := NewCachedMemberLister(lister, cache)
	ctx := context.Background()

	if _, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1", RequesterUserID: "usr_alice"}); err != nil {
		t.Fatalf("warm the cache: %v", err)
	}
	resp, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1", RequesterUserID: "usr_stranger"})
	if err != nil {
		t.Fatalf("cached ListMembers: %v", err)
	}
	found := false
	for _, member := range resp.Members {
		if member.UserID == "usr_stranger" {
			found = true
		}
	}
	if found {
		t.Fatal("a non-member must never appear in the cached member list")
	}
	if got := lister.callCount(); got != 1 {
		t.Fatalf("the stranger's request must be served from cache (no extra rpc), rpc calls = %d", got)
	}
}

func TestCachedListerDoesNotCacheErrors(t *testing.T) {
	lister := &countingLister{err: apperror.Internal("groups rpc down")}
	cache := newFakeMemberCache()
	cached := NewCachedMemberLister(lister, cache)
	ctx := context.Background()

	if _, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1"}); err == nil {
		t.Fatal("expected the rpc error to surface")
	}
	if got := cache.setCount(); got != 0 {
		t.Fatalf("errors must not be cached, cache writes = %d", got)
	}

	lister.mu.Lock()
	lister.err = nil
	lister.members = []GroupMemberInfo{{UserID: "usr_alice", State: "active"}}
	lister.mu.Unlock()

	if _, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1"}); err != nil {
		t.Fatalf("retry after recovery: %v", err)
	}
	if got := lister.callCount(); got != 2 {
		t.Fatalf("rpc calls = %d, want 2 (the failed call must not be cached)", got)
	}
}

func TestNilCacheAlwaysCallsRPC(t *testing.T) {
	lister := &countingLister{members: []GroupMemberInfo{{UserID: "usr_a", State: "active"}}}
	cached := NewCachedMemberLister(lister, nil)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := cached.ListMembers(ctx, ListMembersRequest{GroupID: "grp_1"}); err != nil {
			t.Fatalf("ListMembers: %v", err)
		}
	}
	if got := lister.callCount(); got != 3 {
		t.Fatalf("rpc calls = %d, want 3 without a cache", got)
	}
}

func TestCachedListerWithoutOwnerFailsLoud(t *testing.T) {
	cached := NewCachedMemberLister(nil, newFakeMemberCache())
	if _, err := cached.ListMembers(context.Background(), ListMembersRequest{GroupID: "grp_1"}); err == nil {
		t.Fatal("expected a fail-loud error without an owner lister")
	}
}

func TestActiveMemberIDsFiltersAndDeduplicates(t *testing.T) {
	ids := ActiveMemberIDs([]GroupMemberInfo{
		{UserID: "usr_b", State: "active"},
		{UserID: " usr_a ", State: ""},
		{UserID: "usr_b", State: "active"},
		{UserID: "usr_left", State: "left"},
		{UserID: "", State: "active"},
	})
	if len(ids) != 2 || ids[0] != "usr_b" || ids[1] != "usr_a" {
		t.Fatalf("active ids = %v, want [usr_b usr_a]", ids)
	}
}

var _ MemberSetCache = (*fakeMemberCache)(nil)
var _ GroupMemberLister = (*countingLister)(nil)
var _ = errors.New
