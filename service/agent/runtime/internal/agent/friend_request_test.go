package agent

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeHumanResolver struct {
	internalID string
	publicID   string
	err        error
}

func (f fakeHumanResolver) ResolveHumanTarget(context.Context, string) (string, string, error) {
	return f.internalID, f.publicID, f.err
}

type fakeFriendSender struct {
	agent  string
	target string
	status string
	err    error
}

func (f *fakeFriendSender) RequestFriend(_ context.Context, agentID, targetRef string) (string, error) {
	f.agent = agentID
	f.target = targetRef
	return f.status, f.err
}

func newFriendRequestService(resolver fakeHumanResolver, sender *fakeFriendSender, max int) *FriendRequestService {
	return &FriendRequestService{
		AgentID:       "1002",
		AgentPublicID: "agt_self",
		Resolver:      resolver,
		Sender:        sender,
		Limiter:       NewFriendRequestLimiter(max, time.Hour),
	}
}

func TestFriendRequestSendsAsAgent(t *testing.T) {
	sender := &fakeFriendSender{status: "pending"}
	service := newFriendRequestService(fakeHumanResolver{internalID: "1001", publicID: "hum_target"}, sender, 5)
	result, err := service.Request(context.Background(), "hum_target")
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if sender.agent != "1002" || sender.target != "hum_target" || result.Status != "pending" {
		t.Fatalf("sender=%+v result=%+v", sender, result)
	}
}

func TestFriendRequestRejectsNonHumanOrMissingTarget(t *testing.T) {
	sender := &fakeFriendSender{}
	service := newFriendRequestService(fakeHumanResolver{err: errors.New("not found")}, sender, 5)
	if _, err := service.Request(context.Background(), "agt_other"); !errors.Is(err, ErrFriendTargetInvalid) {
		t.Fatalf("err = %v, want ErrFriendTargetInvalid", err)
	}
	if sender.target != "" {
		t.Fatal("sender must not be called for an invalid target")
	}
	if _, err := service.Request(context.Background(), " "); !errors.Is(err, ErrFriendTargetInvalid) {
		t.Fatalf("empty target err = %v", err)
	}
}

func TestFriendRequestRejectsSelf(t *testing.T) {
	sender := &fakeFriendSender{}
	service := newFriendRequestService(fakeHumanResolver{internalID: "1002", publicID: "agt_self"}, sender, 5)
	if _, err := service.Request(context.Background(), "agt_self"); !errors.Is(err, ErrFriendTargetInvalid) {
		t.Fatalf("err = %v, want ErrFriendTargetInvalid", err)
	}
}

func TestFriendRequestRateLimit(t *testing.T) {
	sender := &fakeFriendSender{status: "pending"}
	service := newFriendRequestService(fakeHumanResolver{publicID: "hum_target"}, sender, 2)
	for i := 0; i < 2; i++ {
		if _, err := service.Request(context.Background(), "hum_target"); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if _, err := service.Request(context.Background(), "hum_target"); !errors.Is(err, ErrFriendRequestRateLimited) {
		t.Fatalf("third request err = %v, want rate limit", err)
	}
}

func TestFriendRequestLimiterWindow(t *testing.T) {
	limiter := NewFriendRequestLimiter(2, time.Hour)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if !limiter.Allow("a", start) || !limiter.Allow("a", start.Add(time.Minute)) {
		t.Fatal("first two requests should pass")
	}
	if limiter.Allow("a", start.Add(2*time.Minute)) {
		t.Fatal("third request within the window must be rejected")
	}
	if !limiter.Allow("a", start.Add(2*time.Hour)) {
		t.Fatal("request after the window must pass")
	}
	if !limiter.Allow("b", start.Add(2*time.Minute)) {
		t.Fatal("another key must have its own budget")
	}
}

func TestFriendRequestSenderErrorIsVisible(t *testing.T) {
	sender := &fakeFriendSender{err: errors.New("social down")}
	service := newFriendRequestService(fakeHumanResolver{publicID: "hum_target"}, sender, 5)
	if _, err := service.Request(context.Background(), "hum_target"); err == nil {
		t.Fatal("expected sender error")
	}
}
