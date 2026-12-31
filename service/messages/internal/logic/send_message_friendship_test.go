package logic

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/service/messages/internal/friendsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/rediscache"
	"github.com/wujunhui99/agents_im/service/messages/internal/relationcache"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
)

// ---- fake relation cache backend -------------------------------------------

type fakeRelationStore struct {
	mu      sync.Mutex
	values  map[string]string
	getErr  error
	setErr  error
	gets    int
	sets    int
	ttls    []time.Duration
	lastKey string
}

func newFakeRelationStore() *fakeRelationStore {
	return &fakeRelationStore{values: map[string]string{}}
}

func (s *fakeRelationStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	s.lastKey = key
	if s.getErr != nil {
		return "", s.getErr
	}
	value, ok := s.values[key]
	if !ok {
		return "", rediscache.ErrMiss
	}
	return value, nil
}

func (s *fakeRelationStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	s.lastKey = key
	s.ttls = append(s.ttls, ttl)
	if s.setErr != nil {
		return s.setErr
	}
	s.values[key] = value
	return nil
}

func (s *fakeRelationStore) Del(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.values, key)
	}
	return nil
}

func (s *fakeRelationStore) snapshot() (gets, sets int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, s.sets
}

// TestSingleChatRequiresFriendship is the behaviour contract of #704 P0-3: a
// non-friend direct message is rejected with 403 BEFORE anything is written.
func TestSingleChatRequiresFriendship(t *testing.T) {
	env := newSendTestEnvWithFriends(t, 64, false)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	_, err := logic.SendMessage(singleTextRequest("cmid-stranger", "hi"))
	if err == nil {
		t.Fatal("expected non-friend single chat to be rejected")
	}
	if st, _ := status.FromError(err); st.Code() != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied (HTTP 403)", st.Code())
	}
	if got := status.Convert(err).Message(); got != "single chat requires friendship" {
		t.Fatalf("message = %q, want the friendship contract message", got)
	}

	// Rejection happens before persistence: no row, no seq consumed.
	env.store.mu.Lock()
	inserts := env.store.inserts
	maxSeq := env.store.maxSeq["single:usr_alice:usr_bob"]
	env.store.mu.Unlock()
	if inserts != 0 || maxSeq != 0 {
		t.Fatalf("rejected send wrote inserts=%d maxSeq=%d, want 0/0", inserts, maxSeq)
	}

	// And nothing was pushed.
	if got := len(env.pusher.snapshot()); got != 0 {
		t.Fatalf("rejected send pushed %d deliveries", got)
	}
}

// TestSingleChatFriendshipCachedAcrossSends proves the relation cache removes the
// per-message friends-rpc call: two sends to the same pair cost one RPC.
func TestSingleChatFriendshipCachedAcrossSends(t *testing.T) {
	env := newSendTestEnv(t, 64)
	store := newFakeRelationStore()
	cache := relationcache.New(store, "agents_im:relation", 60*time.Second)
	// Keep the fake checker (and its call counter) behind the cached wrapper.
	checker := env.friends
	env.svcCtx.Friends = friendsrpc.NewCachedChecker(checker, cache)

	logic := NewSendMessageLogic(context.Background(), env.svcCtx)
	if _, err := logic.SendMessage(singleTextRequest("cmid-c1", "one")); err != nil {
		t.Fatalf("first send: %v", err)
	}
	if _, err := logic.SendMessage(singleTextRequest("cmid-c2", "two")); err != nil {
		t.Fatalf("second send: %v", err)
	}

	if got := checker.callCount(); got != 1 {
		t.Fatalf("friends-rpc calls = %d, want 1 (second send must be a cache hit)", got)
	}
	gets, sets := store.snapshot()
	if gets != 2 || sets != 1 {
		t.Fatalf("cache gets/sets = %d/%d, want 2/1", gets, sets)
	}
	if store.lastKey != "agents_im:relation:usr_alice:usr_bob" {
		t.Fatalf("cache key = %q, want the order-independent pair key", store.lastKey)
	}
}

// TestSingleChatFriendshipFailsOpenWhenRedisFails: a broken Redis must not reject
// traffic — the check falls back to friends-rpc and the send succeeds.
func TestSingleChatFriendshipFailsOpenWhenRedisFails(t *testing.T) {
	env := newSendTestEnv(t, 64)
	store := newFakeRelationStore()
	store.getErr = errors.New("redis: connection refused")
	cache := relationcache.New(store, "", 60*time.Second)
	checker := env.friends
	env.svcCtx.Friends = friendsrpc.NewCachedChecker(checker, cache)

	logic := NewSendMessageLogic(context.Background(), env.svcCtx)
	resp, err := logic.SendMessage(singleTextRequest("cmid-redis-down", "hello"))
	if err != nil {
		t.Fatalf("send must succeed when Redis is down (fail-open), got %v", err)
	}
	if resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("ACK seq = %d, want 1", resp.GetMessage().GetSeq())
	}
	if got := checker.callCount(); got != 1 {
		t.Fatalf("friends-rpc calls = %d, want 1 (fallback)", got)
	}
}

// TestSingleChatFriendshipRejectedWhenRPCFails: only the *cache* is fail-open. A
// friends-rpc failure is a 5xx-class error, never a silent allow.
func TestSingleChatFriendshipRejectedWhenRPCFails(t *testing.T) {
	env := newSendTestEnv(t, 64)
	env.friends.err = errors.New("friends rpc unavailable")

	_, err := NewSendMessageLogic(context.Background(), env.svcCtx).SendMessage(singleTextRequest("cmid-rpc-down", "hi"))
	if err == nil {
		t.Fatal("expected the send to fail when the friendship check cannot be evaluated")
	}
	if st, _ := status.FromError(err); st.Code() != codes.Internal {
		t.Fatalf("code = %v, want Internal", st.Code())
	}
	env.store.mu.Lock()
	inserts := env.store.inserts
	env.store.mu.Unlock()
	if inserts != 0 {
		t.Fatalf("send wrote %d rows despite an unevaluated friendship check", inserts)
	}
}

// TestGroupChatSkipsFriendshipCheck keeps the group path unchanged: membership is
// the authorisation, no friends-rpc call is made.
func TestGroupChatSkipsFriendshipCheck(t *testing.T) {
	env := newSendTestEnv(t, 64)
	env.svcCtx.Groups = fakeGroupMembers{members: []groupsrpc.GroupMemberInfo{
		{UserID: "usr_alice", State: "active"},
		{UserID: "usr_bob", State: "active"},
	}}

	resp, err := NewSendMessageLogic(context.Background(), env.svcCtx).SendMessage(&msg.SendMessageRequest{
		SenderId:    "usr_alice",
		GroupId:     "grp_1",
		ChatType:    "group",
		ClientMsgId: "cmid-group-friends",
		ContentType: "text",
		Content:     "hi group",
	})
	if err != nil {
		t.Fatalf("group send: %v", err)
	}
	if resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("group ACK seq = %d, want 1", resp.GetMessage().GetSeq())
	}
	if got := env.friends.callCount(); got != 0 {
		t.Fatalf("group send made %d friends-rpc calls, want 0", got)
	}
}

// TestSingleChatFriendshipCoexistsWithIdempotency: the rejection never consumes
// the idempotency key, so a retry after becoming friends succeeds with seq 1.
func TestSingleChatFriendshipCoexistsWithIdempotency(t *testing.T) {
	env := newSendTestEnvWithFriends(t, 64, false)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	if _, err := logic.SendMessage(singleTextRequest("cmid-later", "hi")); err == nil {
		t.Fatal("expected rejection while not friends")
	}

	env.friends.mu.Lock()
	env.friends.friends = true
	env.friends.mu.Unlock()

	resp, err := logic.SendMessage(singleTextRequest("cmid-later", "hi"))
	if err != nil {
		t.Fatalf("send after becoming friends: %v", err)
	}
	if resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("ACK seq = %d, want 1 (rejected attempt must not consume a seq)", resp.GetMessage().GetSeq())
	}
}
