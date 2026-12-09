package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	// ErrFriendTargetInvalid means the target is missing, is the Agent itself,
	// or is not a human account.
	ErrFriendTargetInvalid = errors.New("agent: invalid friend target")
	// ErrFriendRequestRateLimited means the Agent exceeded its own request budget.
	ErrFriendRequestRateLimited = errors.New("agent: friend request rate limited")
)

// HumanTargetResolver resolves exactly one explicit human reference.
type HumanTargetResolver interface {
	ResolveHumanTarget(ctx context.Context, ref string) (internalID, publicID string, err error)
}

// FriendRequestSender sends a friend request with the Agent as requester.
type FriendRequestSender interface {
	RequestFriend(ctx context.Context, agentID, targetRef string) (status string, err error)
}

// FriendRequestResult is the outcome of one Agent-initiated request.
type FriendRequestResult struct {
	TargetPublicID string
	Status         string
}

// FriendRequestService owns the one-target, rate-limited Agent-initiated friend
// request capability. It deliberately has no "search users" method: an operator
// or a future Agent tool must name one target, and the runtime + social domain
// both throttle the sender.
type FriendRequestService struct {
	AgentID       string
	AgentPublicID string
	Resolver      HumanTargetResolver
	Sender        FriendRequestSender
	Limiter       *FriendRequestLimiter
}

// Request sends one friend request to one explicit human target.
func (s *FriendRequestService) Request(ctx context.Context, targetRef string) (FriendRequestResult, error) {
	if s == nil || s.Resolver == nil || s.Sender == nil {
		return FriendRequestResult{}, errors.New("agent: friend request service is not configured")
	}
	targetRef = strings.TrimSpace(targetRef)
	if targetRef == "" {
		return FriendRequestResult{}, fmt.Errorf("%w: target_user_id is required", ErrFriendTargetInvalid)
	}
	if s.Limiter != nil {
		if !s.Limiter.Allow(s.AgentID, time.Now()) {
			return FriendRequestResult{}, ErrFriendRequestRateLimited
		}
	}
	_, publicID, err := s.Resolver.ResolveHumanTarget(ctx, targetRef)
	if err != nil {
		return FriendRequestResult{}, fmt.Errorf("%w: %v", ErrFriendTargetInvalid, err)
	}
	if publicID == "" {
		publicID = targetRef
	}
	if s.AgentPublicID != "" && publicID == s.AgentPublicID {
		return FriendRequestResult{}, fmt.Errorf("%w: cannot friend the Agent itself", ErrFriendTargetInvalid)
	}
	status, err := s.Sender.RequestFriend(ctx, s.AgentID, publicID)
	if err != nil {
		return FriendRequestResult{}, err
	}
	if status == "" {
		status = "pending"
	}
	return FriendRequestResult{TargetPublicID: publicID, Status: status}, nil
}

// FriendRequestLimiter is a small in-process rolling-window limiter.
//
// The authoritative, restart-safe budget lives in social-rpc (DB-backed
// per-sender count). This limiter is a cheap first line of defense that stops a
// runaway Agent loop from hammering social-rpc before that check runs.
type FriendRequestLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	events map[string][]time.Time
}

// NewFriendRequestLimiter builds a limiter. max<=0 disables limiting.
func NewFriendRequestLimiter(max int, window time.Duration) *FriendRequestLimiter {
	if window <= 0 {
		window = time.Hour
	}
	return &FriendRequestLimiter{
		max:    max,
		window: window,
		events: make(map[string][]time.Time),
	}
}

// Allow reports whether key may send one more request now.
func (l *FriendRequestLimiter) Allow(key string, now time.Time) bool {
	if l == nil || l.max <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-l.window)
	existing := l.events[key]
	kept := existing[:0]
	for _, event := range existing {
		if event.After(cutoff) {
			kept = append(kept, event)
		}
	}
	if len(kept) >= l.max {
		l.events[key] = kept
		return false
	}
	l.events[key] = append(kept, now)
	return true
}
