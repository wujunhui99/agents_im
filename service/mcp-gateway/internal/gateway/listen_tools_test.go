package gateway_test

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

func TestPrivateListenOneAtATime(t *testing.T) {
	mem := store.NewMemoryListeners()
	ctx := context.Background()
	user := "agt_aaaaaaaaaaaaaaaaaaaaaa"
	first, err := mem.UpsertListener(ctx, user, "session-one-aaaa", boolPtr(true))
	if err != nil || !first.PrivateListen {
		t.Fatalf("first private listen: %+v err=%v", first, err)
	}
	second, err := mem.UpsertListener(ctx, user, "session-two-bbbb", boolPtr(true))
	if err != nil || !second.PrivateListen {
		t.Fatalf("second private listen: %+v err=%v", second, err)
	}
	prev, err := mem.GetListener(ctx, user, "session-one-aaaa")
	if err != nil {
		t.Fatal(err)
	}
	if prev.PrivateListen {
		t.Fatalf("expected first private listener to be replaced")
	}
	cur, err := mem.PrivateListener(ctx, user)
	if err != nil || cur == nil || cur.ListenerID != "session-two-bbbb" {
		t.Fatalf("private listener = %+v", cur)
	}
}

func TestGroupListenIndependentOfPrivate(t *testing.T) {
	mem := store.NewMemoryListeners()
	ctx := context.Background()
	user := "agt_aaaaaaaaaaaaaaaaaaaaaa"
	if _, err := mem.UpsertListener(ctx, user, "session-one-aaaa", boolPtr(true)); err != nil {
		t.Fatal(err)
	}
	if err := mem.SetGroupListen(ctx, user, "session-two-bbbb", "grp_cccccccccccccccccccccc", true); err != nil {
		t.Fatal(err)
	}
	priv, _ := mem.PrivateListener(ctx, user)
	if priv == nil || priv.ListenerID != "session-one-aaaa" {
		t.Fatalf("private listener changed unexpectedly: %+v", priv)
	}
	groups, err := mem.ListGroupListens(ctx, user, "session-two-bbbb")
	if err != nil || len(groups) != 1 || groups[0].GroupID != "grp_cccccccccccccccccccccc" {
		t.Fatalf("group listens = %+v err=%v", groups, err)
	}
}

func TestInviteConsumeAndExpiry(t *testing.T) {
	mem := store.NewMemoryListeners()
	ctx := context.Background()
	err := mem.CreateGroupInvite(ctx, store.GroupInvite{
		Token:         "tok_test_invite_001",
		GroupID:       "grp_cccccccccccccccccccccc",
		CreatorUserID: "agt_aaaaaaaaaaaaaaaaaaaaaa",
		ExpiresAt:     time.Now().UTC().Add(time.Hour),
		MaxUses:       1,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := mem.ConsumeGroupInvite(ctx, "tok_test_invite_001")
	if err != nil || got.UseCount != 1 {
		t.Fatalf("consume = %+v err=%v", got, err)
	}
	if _, err := mem.ConsumeGroupInvite(ctx, "tok_test_invite_001"); err == nil {
		t.Fatal("expected exhausted invite error")
	}
}

func boolPtr(v bool) *bool { return &v }
