// Package friendsrpc adapts the friends.v1.Friends contract to the single-chat
// write path's friendship check, with an optional Redis relation cache in front
// (issue #704 P0-3).
//
// friends.v1 is served by social-rpc on the same gRPC endpoint msg-rpc already
// uses for groups.v1, so no new dependency edge is introduced.
package friendsrpc

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	friendspb "github.com/wujunhui99/agents_im_protocol/friends/v1"
)

// errCheckerNotConfigured mirrors the write path's fail-loud guard.
var errCheckerNotConfigured = apperror.Internal("friendship validator is not configured")

// FriendshipChecker reports whether two accounts are friends.
type FriendshipChecker interface {
	AreFriends(ctx context.Context, userID, friendID string) (bool, error)
}

// Client exposes friends.v1.Friends GetFriendship as FriendshipChecker.
type Client struct {
	rpc friendsclient.Friends
}

// NewClient wraps the generated friends client.
func NewClient(rpc friendsclient.Friends) *Client {
	return &Client{rpc: rpc}
}

// AreFriends returns friends.v1 GetFriendship(...).is_friend. A missing relation
// is (false, nil): friends-rpc returns an empty friendship rather than NotFound.
func (c *Client) AreFriends(ctx context.Context, userID, friendID string) (bool, error) {
	resp, err := c.rpc.GetFriendship(ctx, &friendspb.GetFriendshipRequest{
		UserId:   userID,
		FriendId: friendID,
	})
	if err != nil {
		return false, rpcerror.FromStatus(err)
	}
	friendship := resp.GetFriendship()
	if friendship == nil {
		return false, nil
	}
	return friendship.GetIsFriend(), nil
}

// RelationCache is the relation cache the cached checker reads/writes. The
// concrete implementation is internal/relationcache.Cache.
type RelationCache interface {
	// Get returns the cached friendship, ok=false on a miss.
	Get(ctx context.Context, userA, userB string) (friends bool, ok bool)
	// Set stores the friendship; failures are the cache's problem.
	Set(ctx context.Context, userA, userB string, friends bool)
}

// CachedChecker memoises the friendship of a pair behind the relation cache.
// Redis failures are transparent: they are misses, so the check still reaches
// friends-rpc and traffic is never rejected because the cache is down.
type CachedChecker struct {
	checker FriendshipChecker
	cache   RelationCache
}

// NewCachedChecker wraps a checker. A nil cache disables caching.
func NewCachedChecker(checker FriendshipChecker, cache RelationCache) *CachedChecker {
	return &CachedChecker{checker: checker, cache: cache}
}

// AreFriends answers from the cache when warm, otherwise from friends-rpc and
// back-fills the cache. A friends-rpc error is returned as-is (the write path
// must not guess at authorisation).
func (c *CachedChecker) AreFriends(ctx context.Context, userID, friendID string) (bool, error) {
	if c.checker == nil {
		return false, errCheckerNotConfigured
	}
	if c.cache != nil {
		if friends, ok := c.cache.Get(ctx, userID, friendID); ok {
			return friends, nil
		}
	}
	friends, err := c.checker.AreFriends(ctx, userID, friendID)
	if err != nil {
		return false, err
	}
	if c.cache != nil {
		c.cache.Set(ctx, userID, friendID, friends)
	}
	return friends, nil
}
