//go:build integration

package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
)

// TestPostgresStoreSubscriptionLifecycle exercises the real SQL against a
// database that already has db/migrations/054_subscription.sql applied. It is
// opt-in:
//
//	SUBSCRIPTION_TEST_DATABASE_URL='postgres://...' go test -tags integration ./service/subscription/internal/store -run TestPostgresStoreSubscriptionLifecycle -count=1 -v
func TestPostgresStoreSubscriptionLifecycle(t *testing.T) {
	dsn := os.Getenv("SUBSCRIPTION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SUBSCRIPTION_TEST_DATABASE_URL is not set; skipping subscription PostgreSQL integration test")
	}
	ctx := context.Background()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	defer postgres.Close()
	if err := postgres.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatalf("random id: %v", err)
	}
	subID := "ssub_" + hex.EncodeToString(random[:])
	owner := "hum_integration_" + hex.EncodeToString(random[:8])
	eventID := "evt_integration_" + hex.EncodeToString(random[:8])
	t.Cleanup(func() {
		_, _ = postgres.pool.Exec(context.Background(), `delete from subscription.grant_sync where subscription_id = $1`, subID)
		_, _ = postgres.pool.Exec(context.Background(), `delete from subscription.events where event_id = $1`, eventID)
		_, _ = postgres.pool.Exec(context.Background(), `delete from subscription.subscriptions where id = $1`, subID)
	})

	now := time.Now().UTC().Truncate(time.Second)
	sub := subscription.Subscription{
		ID:                subID,
		OwnerAccountID:    owner,
		OwnerEmail:        "integration@example.test",
		Plan:              "pro",
		Status:            subscription.StatusPending,
		Provider:          "creem",
		ProviderProductID: "prod_pro",
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := postgres.CreatePendingSubscription(ctx, sub); err != nil {
		t.Fatalf("CreatePendingSubscription: %v", err)
	}
	if err := postgres.UpdatePendingCheckout(ctx, subID, "chk_1", "https://checkout.creem.test/1", nil, now); err != nil {
		t.Fatalf("UpdatePendingCheckout: %v", err)
	}
	loaded, ok, err := postgres.GetSubscription(ctx, subID)
	if err != nil || !ok || loaded.Status != subscription.StatusPending || loaded.CheckoutURL != "https://checkout.creem.test/1" {
		t.Fatalf("loaded pending: ok=%v err=%v sub=%+v", ok, err, loaded)
	}

	// Claim the event twice: the first claim is processing, not yet processed.
	state, err := postgres.ClaimEvent(ctx, subscription.Event{
		ID: eventID, Type: "subscription.paid", SubscriptionID: subID, ProviderSubscriptionID: "crem_sub_1",
		OwnerAccountID: owner, CreatedAt: now, Payload: []byte(`{"event_id":"` + eventID + `"}`),
	})
	if err != nil || state.Status != subscription.EventProcessing || state.Attempts != 1 {
		t.Fatalf("claim: state=%+v err=%v", state, err)
	}

	// Apply the paid state with deterministic entitlement pushes.
	periodStart := now
	periodEnd := now.AddDate(0, 1, 0)
	loaded.ProviderSubscriptionID = "crem_sub_1"
	loaded.ProviderCustomerID = "cus_1"
	loaded.Status = subscription.StatusActive
	loaded.CurrentPeriodStart = &periodStart
	loaded.CurrentPeriodEnd = &periodEnd
	loaded.LastEventAt = &now
	loaded.LastEventID = eventID
	loaded.UpdatedAt = now
	identity := subscription.SyncDesired{
		Target: subscription.TargetIdentity, SubscriptionID: subID, OwnerAccountID: owner, Plan: "pro",
		Seats: 60, Status: subscription.EntitlementActive, StartsAt: periodStart, ExpiresAt: periodEnd,
		IdempotencyKey: "subsync_integration_identity_" + subID,
	}
	mailbox := identity
	mailbox.Target = subscription.TargetMailbox
	mailbox.IdempotencyKey = "subsync_integration_mailbox_" + subID
	pending, err := postgres.ApplyState(ctx, loaded, loaded.Version, []subscription.SyncDesired{identity, mailbox})
	if err != nil {
		t.Fatalf("ApplyState: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending sync rows = %d", len(pending))
	}
	// Optimistic concurrency conflict with a stale version.
	if _, err := postgres.ApplyState(ctx, loaded, loaded.Version, nil); !errors.Is(err, subscription.ErrVersionConflict) {
		t.Fatalf("stale version err = %v", err)
	}
	if _, ok, err := postgres.GetLiveByOwner(ctx, owner); err != nil || !ok {
		t.Fatalf("GetLiveByOwner: ok=%v err=%v", ok, err)
	}
	firstPending, err := postgres.ListPendingSync(ctx, 100)
	if err != nil {
		t.Fatalf("ListPendingSync: %v", err)
	}
	foundPending := false
	for _, item := range firstPending {
		if item.IdempotencyKey == identity.IdempotencyKey {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("pending sync not listed")
	}
	if err := postgres.RecordSyncFailure(ctx, identity.IdempotencyKey, "identity sync failed with HTTP 500", now); err != nil {
		t.Fatalf("RecordSyncFailure: %v", err)
	}
	if err := postgres.MarkSyncSynced(ctx, identity.IdempotencyKey, now); err != nil {
		t.Fatalf("MarkSyncSynced identity: %v", err)
	}
	if err := postgres.MarkSyncSynced(ctx, mailbox.IdempotencyKey, now); err != nil {
		t.Fatalf("MarkSyncSynced mailbox: %v", err)
	}
	if rest, err := postgres.ListPendingSyncForSubscription(ctx, subID); err != nil || len(rest) != 0 {
		t.Fatalf("pending after sync: %d err=%v", len(rest), err)
	}
	if err := postgres.MarkEventProcessed(ctx, eventID, now); err != nil {
		t.Fatalf("MarkEventProcessed: %v", err)
	}
	state, err = postgres.ClaimEvent(ctx, subscription.Event{ID: eventID, Type: "subscription.paid", CreatedAt: now})
	if err != nil || state.Status != subscription.EventProcessed {
		t.Fatalf("processed claim: state=%+v err=%v", state, err)
	}

	// A second live subscription for the same owner is rejected by the unique index.
	var random2 [16]byte
	if _, err := rand.Read(random2[:]); err != nil {
		t.Fatalf("random second id: %v", err)
	}
	second := sub
	second.ID = "ssub_" + hex.EncodeToString(random2[:])
	second.Status = subscription.StatusPending
	if err := postgres.CreatePendingSubscription(ctx, second); err != nil {
		t.Fatalf("CreatePendingSubscription second: %v", err)
	}
	t.Cleanup(func() {
		_, _ = postgres.pool.Exec(context.Background(), `delete from subscription.subscriptions where id = $1`, second.ID)
	})
	if _, err := postgres.pool.Exec(ctx, `update subscription.subscriptions set status = 'active' where id = $1`, second.ID); err == nil {
		t.Fatal("unique live-subscription index must reject a second live row")
	}
}
