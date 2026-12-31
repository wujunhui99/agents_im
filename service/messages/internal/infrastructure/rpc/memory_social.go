package rpc

import (
	"context"
	"strings"
	"sync"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/messages/internal/friendsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
)

// MemorySocial is the Storage.Backend=memory replacement for the social RPC
// dependency pair (friends.v1 / groups.v1). It answers the two questions the
// message path asks the social context:
//
//   - AreFriends: may these two accounts start a single-chat conversation?
//   - ListMembers: who is in this group, and is the requester one of them?
//
// Data comes from the same JSON seed as the memory public-id directory
// (memoryseed.Seed.Friendships / GroupMembers). A pair/group missing from the
// seed is denied, never allowed: an empty seed must not silently disable the
// authorization checks that Postgres mode performs.
//
// It is selected only when Storage.Backend=memory; production keeps the real
// social RPC clients.
type MemorySocial struct {
	mu        sync.RWMutex
	friends   map[string]map[string]struct{}
	groupIDs  map[string]struct{}
	members   map[string]map[string]struct{}
	memberIDs map[string][]string
}

var (
	_ friendsrpc.FriendshipChecker = (*MemorySocial)(nil)
	_ groupsrpc.GroupMemberLister  = (*MemorySocial)(nil)
)

// NewMemorySocial indexes a validated seed. A nil seed is an empty (deny-all)
// ACL.
func NewMemorySocial(seed *memoryseed.Seed) *MemorySocial {
	social := &MemorySocial{
		friends:   make(map[string]map[string]struct{}),
		groupIDs:  make(map[string]struct{}),
		members:   make(map[string]map[string]struct{}),
		memberIDs: make(map[string][]string),
	}
	if seed == nil {
		return social
	}
	for _, pair := range seed.Friendships {
		left, right := strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
		if left == "" || right == "" {
			continue
		}
		social.addFriend(left, right)
		social.addFriend(right, left)
	}
	for rawGroupID, rawMembers := range seed.GroupMembers {
		groupID := strings.TrimSpace(rawGroupID)
		if groupID == "" {
			continue
		}
		social.groupIDs[groupID] = struct{}{}
		set := make(map[string]struct{}, len(rawMembers))
		ordered := make([]string, 0, len(rawMembers))
		for _, rawMember := range rawMembers {
			member := strings.TrimSpace(rawMember)
			if member == "" {
				continue
			}
			if _, exists := set[member]; exists {
				continue
			}
			set[member] = struct{}{}
			ordered = append(ordered, member)
		}
		social.members[groupID] = set
		social.memberIDs[groupID] = ordered
	}
	return social
}

func (s *MemorySocial) addFriend(left, right string) {
	set, ok := s.friends[left]
	if !ok {
		set = make(map[string]struct{})
		s.friends[left] = set
	}
	set[right] = struct{}{}
}

// AreFriends reports whether the seed declares the pair as friends.
func (s *MemorySocial) AreFriends(_ context.Context, userID, friendID string) (bool, error) {
	userID, friendID = strings.TrimSpace(userID), strings.TrimSpace(friendID)
	if userID == "" || friendID == "" || userID == friendID {
		return false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	set, ok := s.friends[userID]
	if !ok {
		return false, nil
	}
	_, friends := set[friendID]
	return friends, nil
}

// ListMembers returns a group's active members. The requester must be one of
// them, mirroring groups-rpc ListMembers: a non-member gets Forbidden and an
// unknown group NotFound. The write path resolves participants from this list,
// so the requester check here is defence in depth, not the only gate.
func (s *MemorySocial) ListMembers(_ context.Context, req groupsrpc.ListMembersRequest) (groupsrpc.ListMembersResponse, error) {
	groupID := strings.TrimSpace(req.GroupID)
	requester := strings.TrimSpace(req.RequesterUserID)
	s.mu.RLock()
	defer s.mu.RUnlock()
	set, ok := s.members[groupID]
	if !ok {
		return groupsrpc.ListMembersResponse{}, apperror.NotFound("group not found")
	}
	if requester == "" {
		return groupsrpc.ListMembersResponse{}, apperror.Forbidden("caller is not a group member")
	}
	if _, member := set[requester]; !member {
		return groupsrpc.ListMembersResponse{}, apperror.Forbidden("caller is not a group member")
	}
	ordered := s.memberIDs[groupID]
	members := make([]groupsrpc.GroupMemberInfo, 0, len(ordered))
	for _, userID := range ordered {
		members = append(members, groupsrpc.GroupMemberInfo{
			GroupID: groupID,
			UserID:  userID,
			State:   "active",
		})
	}
	return groupsrpc.ListMembersResponse{GroupID: groupID, Members: members}, nil
}

// Counts reports the seeded relationship numbers for the startup banner.
func (s *MemorySocial) Counts() (friendships, groups int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	// Each friendship is stored twice (a->b and b->a); report pairs.
	pairs := 0
	for left, set := range s.friends {
		for right := range set {
			if left < right {
				pairs++
			}
		}
	}
	return pairs, len(s.groupIDs)
}
