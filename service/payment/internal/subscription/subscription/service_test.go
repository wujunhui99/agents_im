package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
)

var (
	testPeriodStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	testPeriodEnd   = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
)

func wantAPIError(t *testing.T, err error, status int, code string) *APIError {
	t.Helper()
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want APIError %d %s", err, status, code)
	}
	if apiErr.Status != status || (code != "" && apiErr.Code != code) {
		t.Fatalf("APIError = %d/%s, want %d/%s", apiErr.Status, apiErr.Code, status, code)
	}
	return apiErr
}

func mustCheckout(t *testing.T, h *testHarness, owner, plan string) Subscription {
	t.Helper()
	result, err := h.service.CreateCheckout(context.Background(), CreateCheckoutInput{
		OwnerAccountID: owner,
		OwnerEmail:     "owner@example.test",
		Plan:           plan,
	})
	if err != nil {
		t.Fatalf("CreateCheckout(%s): %v", plan, err)
	}
	return result.Subscription
}

func eventFor(sub Subscription, eventID, eventType, plan, productID string, start, end, at time.Time) provider.WebhookEvent {
	event := provider.WebhookEvent{
		EventID:                eventID,
		EventType:              eventType,
		CreatedAt:              at,
		SubscriptionID:         sub.ID,
		ProviderSubscriptionID: "crem_sub_1",
		ProviderCustomerID:     "cus_1",
		OwnerAccountID:         sub.OwnerAccountID,
		Plan:                   plan,
		ProductID:              productID,
		Status:                 "active",
	}
	if !start.IsZero() {
		s := start
		event.CurrentPeriodStart = &s
	}
	if !end.IsZero() {
		e := end
		event.CurrentPeriodEnd = &e
	}
	return event
}

func activate(t *testing.T, h *testHarness, owner, plan string, start, end time.Time) Subscription {
	t.Helper()
	sub := mustCheckout(t, h, owner, plan)
	ev := eventFor(sub, "evt_paid_"+sub.ID, "subscription.paid", plan, h.products[plan], start, end, start)
	if err := h.service.HandleWebhook(context.Background(), ev); err != nil {
		t.Fatalf("activation webhook: %v", err)
	}
	reloaded, ok, err := h.store.GetSubscription(context.Background(), sub.ID)
	if err != nil || !ok {
		t.Fatalf("reload activated subscription: ok=%v err=%v", ok, err)
	}
	return reloaded
}

func TestCheckoutCreatesPendingAndRejectsExistingLive(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	owner := "hum_owner_1"
	result, err := h.service.CreateCheckout(ctx, CreateCheckoutInput{
		OwnerAccountID: owner,
		OwnerEmail:     "owner@example.test",
		Plan:           "pro",
	})
	if err != nil {
		t.Fatalf("CreateCheckout: %v", err)
	}
	sub := result.Subscription
	if !strings.HasPrefix(sub.ID, "ssub_") || len(sub.ID) != len("ssub_")+32 {
		t.Fatalf("subscription id = %q", sub.ID)
	}
	if result.CheckoutURL == "" || sub.Status != StatusPending || sub.Plan != "pro" {
		t.Fatalf("checkout result = %+v", result)
	}
	if len(h.provider.checkoutCall) != 1 {
		t.Fatalf("provider checkout calls = %d", len(h.provider.checkoutCall))
	}
	call := h.provider.checkoutCall[0]
	if call.SubscriptionID != sub.ID || call.OwnerAccountID != owner || call.OwnerEmail != "owner@example.test" ||
		call.Plan != "pro" || call.ProductID != "prod_pro" ||
		call.SuccessURL != "https://agtim.io/me/subscription?checkout=success" {
		t.Fatalf("provider checkout request = %+v", call)
	}
	projection := Project(sub, h.clock.now)
	if projection.Status != "pending" || projection.Plan != "pro" || projection.PlanName != "Pro" ||
		projection.PendingPlan != nil || projection.CheckoutURL == nil || *projection.CheckoutURL != result.CheckoutURL ||
		projection.Entitlements.Agents != 60 || projection.Entitlements.Mailboxes != 60 ||
		projection.CreatedAt == "" || projection.UpdatedAt == "" || projection.CurrentPeriodEnd != nil {
		t.Fatalf("projection = %+v", projection)
	}
	if h.syncer.callCount() != 0 {
		t.Fatalf("pending checkout must not sync entitlements, calls=%d", h.syncer.callCount())
	}

	// Mark it live and ensure a new checkout is rejected.
	sub.Status = StatusActive
	sub.ProviderSubscriptionID = "crem_sub_1"
	start, end := testPeriodStart, testPeriodEnd
	sub.CurrentPeriodStart = &start
	sub.CurrentPeriodEnd = &end
	if _, err := h.store.ApplyState(ctx, sub, sub.Version, nil); err != nil {
		t.Fatalf("ApplyState: %v", err)
	}
	_, err = h.service.CreateCheckout(ctx, CreateCheckoutInput{OwnerAccountID: owner, OwnerEmail: "owner@example.test", Plan: "plus"})
	wantAPIError(t, err, http.StatusConflict, "already_subscribed")

	valid := CreateCheckoutInput{OwnerAccountID: "hum_owner_2", OwnerEmail: "owner2@example.test", Plan: "plus"}
	for _, mutate := range []func(*CreateCheckoutInput){
		func(in *CreateCheckoutInput) { in.OwnerAccountID = "agt_owner" },
		func(in *CreateCheckoutInput) { in.OwnerEmail = "not-an-email" },
		func(in *CreateCheckoutInput) { in.Plan = "enterprise" },
	} {
		input := valid
		mutate(&input)
		_, err := h.service.CreateCheckout(ctx, input)
		wantAPIError(t, err, http.StatusBadRequest, "")
	}
}

func TestCheckoutProviderFailureDeletesPendingRow(t *testing.T) {
	h := newTestHarness(t)
	h.provider.checkoutErr = &provider.CreemAPIError{Status: 502, Message: "boom"}
	ctx := context.Background()
	_, err := h.service.CreateCheckout(ctx, CreateCheckoutInput{
		OwnerAccountID: "hum_owner_1", OwnerEmail: "owner@example.test", Plan: "plus",
	})
	wantAPIError(t, err, http.StatusBadGateway, "provider_checkout_failed")
	sub, ok, err := h.store.GetLatestByOwner(ctx, "hum_owner_1")
	if err != nil || ok {
		t.Fatalf("failed checkout must remove pending row: ok=%v sub=%+v err=%v", ok, sub, err)
	}
}

func TestCancelPendingCheckoutHidesItAndKeepsLatePaymentPath(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	owner := "hum_owner_1"
	pending := mustCheckout(t, h, owner, "pro")
	if pending.CheckoutURL == "" || pending.Status != StatusPending {
		t.Fatalf("pending checkout = %+v", pending)
	}

	canceled, err := h.service.Cancel(ctx, owner)
	if err != nil {
		t.Fatalf("Cancel pending: %v", err)
	}
	if canceled.Status != StatusCanceled || canceled.CancelAtPeriodEnd || canceled.CheckoutURL != "" {
		t.Fatalf("canceled pending checkout = %+v", canceled)
	}
	if len(h.provider.cancels) != 0 {
		t.Fatalf("pending cancel must not call provider Cancel: %+v", h.provider.cancels)
	}
	if h.syncer.callCount() != 0 {
		t.Fatalf("pending cancel must not sync entitlements: calls=%d", h.syncer.callCount())
	}
	stored, ok, err := h.store.GetSubscription(ctx, pending.ID)
	if err != nil || !ok || stored.Status != StatusCanceled || stored.CheckoutURL != "" {
		t.Fatalf("stored canceled checkout: ok=%v err=%v sub=%+v", ok, err, stored)
	}
	if _, ok, err := h.service.GetSubscription(ctx, owner); err != nil || ok {
		t.Fatalf("canceled checkout must be hidden from GetSubscription: ok=%v err=%v", ok, err)
	}
	_, err = h.service.Cancel(ctx, owner)
	wantAPIError(t, err, http.StatusNotFound, "subscription_not_found")

	// A paid webhook arriving after the local cancel still activates the
	// checkout the user completed in the hosted page.
	paidAt := h.clock.now.Add(time.Minute)
	h.clock.now = paidAt
	paid := eventFor(pending, "evt_late_paid", "subscription.paid", "pro", h.products["pro"], testPeriodStart, testPeriodEnd, paidAt)
	if err := h.service.HandleWebhook(ctx, paid); err != nil {
		t.Fatalf("late paid webhook: %v", err)
	}
	activated, ok, err := h.store.GetSubscription(ctx, pending.ID)
	if err != nil || !ok || activated.Status != StatusActive || activated.ProviderSubscriptionID != "crem_sub_1" {
		t.Fatalf("late activated checkout: ok=%v err=%v sub=%+v", ok, err, activated)
	}
	if h.syncer.callCount() != 2 {
		t.Fatalf("late activation must sync both entitlements: calls=%d", h.syncer.callCount())
	}
	if current, ok, err := h.service.GetSubscription(ctx, owner); err != nil || !ok || current.ID != pending.ID {
		t.Fatalf("activated subscription must stay visible: ok=%v err=%v sub=%+v", ok, err, current)
	}

	// A fresh checkout can be created after abandoning the previous one.
	h2 := newTestHarness(t)
	first := mustCheckout(t, h2, owner, "starter")
	if _, err := h2.service.Cancel(ctx, owner); err != nil {
		t.Fatalf("Cancel first pending: %v", err)
	}
	second := mustCheckout(t, h2, owner, "plus")
	if second.ID == first.ID || second.Status != StatusPending || second.Plan != "plus" {
		t.Fatalf("new checkout after cancel = %+v", second)
	}

	// Stale pending checkouts expired by the reaper are hidden the same way.
	h3 := newTestHarness(t)
	mustCheckout(t, h3, owner, "starter")
	h3.clock.now = h3.clock.now.Add(25 * time.Hour)
	if err := h3.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce stale pending: %v", err)
	}
	if _, ok, err := h3.service.GetSubscription(ctx, owner); err != nil || ok {
		t.Fatalf("expired pending checkout must be hidden: ok=%v err=%v", ok, err)
	}
}

func TestWebhookCorrelationPaidIdempotencyAndRejections(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := mustCheckout(t, h, "hum_owner_1", "pro")

	// checkout.completed attaches provider ids but grants nothing.
	completed := eventFor(sub, "evt_completed", "checkout.completed", "pro", "prod_pro", time.Time{}, time.Time{}, h.clock.now)
	if err := h.service.HandleWebhook(ctx, completed); err != nil {
		t.Fatalf("checkout.completed: %v", err)
	}
	reloaded, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if reloaded.Status != StatusPending || reloaded.ProviderSubscriptionID != "crem_sub_1" || reloaded.ProviderCustomerID != "cus_1" {
		t.Fatalf("after checkout.completed: %+v", reloaded)
	}
	if h.syncer.callCount() != 0 {
		t.Fatalf("checkout.completed must not grant: calls=%d", h.syncer.callCount())
	}

	// subscription.paid grants and renews with seats of the mapped product plan.
	paid := eventFor(reloaded, "evt_paid_1", "subscription.paid", "pro", "prod_pro", testPeriodStart, testPeriodEnd, h.clock.now.Add(time.Minute))
	if err := h.service.HandleWebhook(ctx, paid); err != nil {
		t.Fatalf("subscription.paid: %v", err)
	}
	reloaded, _, _ = h.store.GetSubscription(ctx, sub.ID)
	if reloaded.Status != StatusActive || reloaded.Plan != "pro" || reloaded.CurrentPeriodEnd == nil ||
		!reloaded.CurrentPeriodEnd.Equal(testPeriodEnd) || reloaded.PendingPlan != "" {
		t.Fatalf("after paid: %+v", reloaded)
	}
	if h.syncer.callCount() != 2 {
		t.Fatalf("sync calls after paid = %d, want 2", h.syncer.callCount())
	}
	identity := h.syncer.callsFor(TargetIdentity)
	mailbox := h.syncer.callsFor(TargetMailbox)
	if len(identity) != 1 || len(mailbox) != 1 {
		t.Fatalf("sync targets = %d/%d", len(identity), len(mailbox))
	}
	for _, desired := range []SyncDesired{identity[0], mailbox[0]} {
		if desired.Seats != 60 || desired.Status != EntitlementActive || desired.OwnerAccountID != "hum_owner_1" ||
			desired.SubscriptionID != sub.ID || desired.Plan != "pro" ||
			!desired.StartsAt.Equal(testPeriodStart) || !desired.ExpiresAt.Equal(testPeriodEnd) ||
			!strings.HasPrefix(desired.IdempotencyKey, "subsync_") {
			t.Fatalf("desired = %+v", desired)
		}
	}
	if identity[0].IdempotencyKey == mailbox[0].IdempotencyKey {
		t.Fatal("identity and mailbox keys must differ")
	}

	// Replaying the same event id is a no-op.
	if err := h.service.HandleWebhook(ctx, paid); err != nil {
		t.Fatalf("replay paid: %v", err)
	}
	if h.syncer.callCount() != 2 {
		t.Fatalf("replay must not resync: calls=%d", h.syncer.callCount())
	}

	// A stale event (older created_at) is ignored.
	stale := eventFor(reloaded, "evt_stale", "subscription.past_due", "pro", "prod_pro", testPeriodStart, testPeriodEnd, h.clock.now.Add(time.Minute-time.Second))
	if err := h.service.HandleWebhook(ctx, stale); err != nil {
		t.Fatalf("stale event: %v", err)
	}
	reloaded, _, _ = h.store.GetSubscription(ctx, sub.ID)
	if reloaded.Status != StatusActive {
		t.Fatalf("stale event changed status: %+v", reloaded)
	}
	record := h.store.events["evt_stale"]
	if record == nil || record.status != EventProcessed {
		t.Fatalf("stale event ledger = %+v", record)
	}

	// Owner mismatch and unknown subscription fail explicitly.
	mismatch := eventFor(reloaded, "evt_mismatch", "subscription.paid", "pro", "prod_pro", testPeriodStart, testPeriodEnd, h.clock.now.Add(2*time.Minute))
	mismatch.OwnerAccountID = "hum_other_owner"
	wantAPIError(t, h.service.HandleWebhook(ctx, mismatch), http.StatusBadRequest, "owner_mismatch")
	unknown := eventFor(reloaded, "evt_unknown", "subscription.paid", "pro", "prod_pro", testPeriodStart, testPeriodEnd, h.clock.now.Add(3*time.Minute))
	unknown.SubscriptionID = "ssub_ffffffffffffffffffffffffffffffff"
	unknown.ProviderSubscriptionID = "crem_unknown"
	wantAPIError(t, h.service.HandleWebhook(ctx, unknown), http.StatusNotFound, "subscription_not_found")
}

func TestUpgradeImmediateAndPaymentDeclined402(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := activate(t, h, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	if h.syncer.callCount() != 2 {
		t.Fatalf("activation sync calls = %d", h.syncer.callCount())
	}
	updated, err := h.service.Upgrade(ctx, "hum_owner_1", "pro")
	if err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	if updated.Plan != "pro" || updated.PendingPlan != "" || updated.CurrentPeriodEnd == nil || !updated.CurrentPeriodEnd.Equal(testPeriodEnd) {
		t.Fatalf("upgraded = %+v", updated)
	}
	if len(h.provider.upgrades) != 1 {
		t.Fatalf("upgrade calls = %d", len(h.provider.upgrades))
	}
	call := h.provider.upgrades[0]
	if call.providerSubscriptionID != "crem_sub_1" || call.productID != "prod_pro" || call.behavior != provider.UpdateBehaviorProrationChargeImmediately {
		t.Fatalf("upgrade call = %+v", call)
	}
	if h.syncer.callCount() != 4 {
		t.Fatalf("sync calls after upgrade = %d", h.syncer.callCount())
	}
	lastIdentity := h.syncer.callsFor(TargetIdentity)
	if len(lastIdentity) != 2 || lastIdentity[1].Seats != 60 || lastIdentity[1].Plan != "pro" {
		t.Fatalf("upgrade entitlement sync = %+v", lastIdentity)
	}
	stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if stored.Plan != "pro" {
		t.Fatalf("stored plan = %q", stored.Plan)
	}

	// 402 payment declined leaves state untouched.
	h2 := newTestHarness(t)
	activate(t, h2, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	h2.provider.upgradeFn = func(string, string, string) (provider.SubscriptionSnapshot, error) {
		return provider.SubscriptionSnapshot{}, &provider.CreemAPIError{Status: http.StatusPaymentRequired, Message: "card declined", Code: "card_declined"}
	}
	_, err = h2.service.Upgrade(context.Background(), "hum_owner_1", "pro")
	wantAPIError(t, err, http.StatusPaymentRequired, "payment_declined")
	stored2, _, _ := h2.store.GetLatestByOwner(context.Background(), "hum_owner_1")
	if stored2.Plan != "plus" || h2.syncer.callCount() != 2 {
		t.Fatalf("402 must leave state unchanged: plan=%q syncs=%d", stored2.Plan, h2.syncer.callCount())
	}
}

func TestDowngradeScheduledReaperApplyAndRenewal(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := activate(t, h, "hum_owner_1", "pro", testPeriodStart, testPeriodEnd)

	updated, err := h.service.Upgrade(ctx, "hum_owner_1", "starter")
	if err != nil {
		t.Fatalf("downgrade Upgrade: %v", err)
	}
	if updated.Plan != "pro" || updated.PendingPlan != "starter" || len(h.provider.upgrades) != 0 || h.syncer.callCount() != 2 {
		t.Fatalf("downgrade must only store pending: sub=%+v upgrades=%d syncs=%d", updated, len(h.provider.upgrades), h.syncer.callCount())
	}
	projection := Project(updated, h.clock.now)
	if projection.PendingPlan == nil || *projection.PendingPlan != "starter" || projection.Entitlements.Agents != 60 {
		t.Fatalf("downgrade projection = %+v", projection)
	}

	// Outside the final hour: nothing is applied to Creem.
	h.clock.now = testPeriodEnd.Add(-2 * time.Hour)
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce outside window: %v", err)
	}
	if len(h.provider.upgrades) != 0 {
		t.Fatalf("downgrade applied too early: %+v", h.provider.upgrades)
	}

	// Inside the final hour: one proration-none upgrade, served plan unchanged.
	h.clock.now = testPeriodEnd.Add(-30 * time.Minute)
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce inside window: %v", err)
	}
	if len(h.provider.upgrades) != 1 {
		t.Fatalf("downgrade upgrade calls = %d", len(h.provider.upgrades))
	}
	call := h.provider.upgrades[0]
	if call.productID != "prod_starter" || call.behavior != provider.UpdateBehaviorProrationNone {
		t.Fatalf("downgrade call = %+v", call)
	}
	stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if !stored.PendingDowngradeApplied || stored.Plan != "pro" || stored.PendingPlan != "starter" {
		t.Fatalf("after apply: %+v", stored)
	}
	if h.syncer.callCount() != 2 {
		t.Fatalf("applying pending downgrade must not change served entitlement: syncs=%d", h.syncer.callCount())
	}
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce repeat: %v", err)
	}
	if len(h.provider.upgrades) != 1 {
		t.Fatalf("pending downgrade re-applied: %+v", h.provider.upgrades)
	}

	// Provider update with the lower product for the same period keeps the
	// served entitlement until renewal.
	update := eventFor(stored, "evt_update_lower", "subscription.update", "starter", "prod_starter", testPeriodStart, testPeriodEnd, h.clock.now.Add(time.Minute))
	if err := h.service.HandleWebhook(ctx, update); err != nil {
		t.Fatalf("subscription.update lower: %v", err)
	}
	stored, _, _ = h.store.GetSubscription(ctx, sub.ID)
	if stored.Plan != "pro" || !stored.PendingDowngradeApplied || h.syncer.callCount() != 2 {
		t.Fatalf("update lower same period changed served entitlement: sub=%+v syncs=%d", stored, h.syncer.callCount())
	}

	// subscription.paid for the new period applies the lower product.
	h.clock.now = testPeriodEnd.Add(5 * time.Minute)
	renewalEnd := testPeriodEnd.AddDate(0, 1, 0)
	paid := eventFor(stored, "evt_paid_renewal", "subscription.paid", "starter", "prod_starter", testPeriodEnd, renewalEnd, h.clock.now)
	if err := h.service.HandleWebhook(ctx, paid); err != nil {
		t.Fatalf("renewal paid: %v", err)
	}
	stored, _, _ = h.store.GetSubscription(ctx, sub.ID)
	if stored.Plan != "starter" || stored.PendingPlan != "" || stored.PendingDowngradeApplied ||
		stored.CurrentPeriodEnd == nil || !stored.CurrentPeriodEnd.Equal(renewalEnd) {
		t.Fatalf("after renewal: %+v", stored)
	}
	if h.syncer.callCount() != 4 {
		t.Fatalf("renewal sync calls = %d, want 4", h.syncer.callCount())
	}
	identity := h.syncer.callsFor(TargetIdentity)
	last := identity[len(identity)-1]
	if last.Seats != 12 || last.Plan != "starter" || !last.ExpiresAt.Equal(renewalEnd) {
		t.Fatalf("renewal entitlement = %+v", last)
	}
}

func TestCancelResumeAndExpiryRevokeEntitlements(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := activate(t, h, "hum_owner_1", "pro", testPeriodStart, testPeriodEnd)

	cancelled, err := h.service.Cancel(ctx, "hum_owner_1")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cancelled.Status != StatusScheduledCancel || !cancelled.CancelAtPeriodEnd || cancelled.Plan != "pro" {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	if len(h.provider.cancels) != 1 || h.provider.cancels[0] != "crem_sub_1" {
		t.Fatalf("provider cancels = %+v", h.provider.cancels)
	}
	if h.syncer.callCount() != 2 {
		t.Fatalf("scheduled cancel must keep entitlement: syncs=%d", h.syncer.callCount())
	}
	projection := Project(cancelled, h.clock.now)
	if !projection.CancelAtPeriodEnd || projection.Entitlements.Agents != 60 {
		t.Fatalf("scheduled cancel projection = %+v", projection)
	}
	// Idempotent cancel.
	again, err := h.service.Cancel(ctx, "hum_owner_1")
	if err != nil || len(h.provider.cancels) != 1 || again.Status != StatusScheduledCancel {
		t.Fatalf("idempotent cancel: err=%v calls=%d sub=%+v", err, len(h.provider.cancels), again)
	}

	resumed, err := h.service.Resume(ctx, "hum_owner_1")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed.Status != StatusActive || resumed.CancelAtPeriodEnd {
		t.Fatalf("resumed = %+v", resumed)
	}
	if len(h.provider.resumes) != 1 || h.provider.resumes[0] != "crem_sub_1" {
		t.Fatalf("provider resumes = %+v", h.provider.resumes)
	}

	if _, err := h.service.Cancel(ctx, "hum_owner_1"); err != nil {
		t.Fatalf("second Cancel: %v", err)
	}
	h.clock.now = testPeriodEnd.Add(time.Minute)
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce expiry: %v", err)
	}
	stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if stored.Status != StatusExpired || stored.CancelAtPeriodEnd || stored.RevokedAt == nil || !stored.RevokedAt.Equal(testPeriodEnd) {
		t.Fatalf("expired = %+v", stored)
	}
	if h.syncer.callCount() != 4 {
		t.Fatalf("expiry sync calls = %d, want 4", h.syncer.callCount())
	}
	identity := h.syncer.callsFor(TargetIdentity)
	revoked := identity[len(identity)-1]
	mailbox := h.syncer.callsFor(TargetMailbox)
	revokedMailbox := mailbox[len(mailbox)-1]
	for _, desired := range []SyncDesired{revoked, revokedMailbox} {
		if desired.Seats != 0 || desired.Status != EntitlementRevoked || !desired.ExpiresAt.Equal(testPeriodEnd) {
			t.Fatalf("revoked desired = %+v", desired)
		}
	}
	expiredProjection := Project(stored, h.clock.now)
	if expiredProjection.Entitlements.Agents != 0 || expiredProjection.Entitlements.Mailboxes != 0 || expiredProjection.CheckoutURL != nil {
		t.Fatalf("expired projection = %+v", expiredProjection)
	}

	// The canceled webhook revokes immediately at the event time.
	h2 := newTestHarness(t)
	sub2 := activate(t, h2, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	canceledAt := h2.clock.now.Add(10 * time.Minute)
	canceledEvent := eventFor(sub2, "evt_canceled", "subscription.canceled", "plus", "prod_plus", testPeriodStart, testPeriodEnd, canceledAt)
	if err := h2.service.HandleWebhook(context.Background(), canceledEvent); err != nil {
		t.Fatalf("subscription.canceled: %v", err)
	}
	stored2, _, _ := h2.store.GetSubscription(context.Background(), sub2.ID)
	if stored2.Status != StatusCanceled || stored2.RevokedAt == nil || !stored2.RevokedAt.Equal(canceledAt) {
		t.Fatalf("canceled webhook = %+v", stored2)
	}
	if h2.syncer.callCount() != 4 {
		t.Fatalf("canceled webhook sync calls = %d", h2.syncer.callCount())
	}
	last2 := h2.syncer.callsFor(TargetIdentity)
	if last2[len(last2)-1].Status != EntitlementRevoked || last2[len(last2)-1].Seats != 0 ||
		!last2[len(last2)-1].ExpiresAt.Equal(canceledAt) {
		t.Fatalf("canceled desired = %+v", last2[len(last2)-1])
	}
}

func TestPastDueUnpaidPausedKeepPaidThroughPeriod(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := activate(t, h, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	h.clock.now = testPeriodStart.Add(2 * time.Hour)

	laterEnd := testPeriodEnd.AddDate(0, 1, 0)
	events := []struct {
		id     string
		typ    string
		status string
		at     time.Time
	}{
		{"evt_past_due", "subscription.past_due", StatusPastDue, testPeriodStart.Add(1 * time.Minute)},
		{"evt_unpaid", "subscription.unpaid", StatusUnpaid, testPeriodStart.Add(2 * time.Minute)},
		{"evt_paused", "subscription.paused", StatusPaused, testPeriodStart.Add(3 * time.Minute)},
	}
	for _, item := range events {
		ev := eventFor(sub, item.id, item.typ, "plus", "prod_plus", testPeriodStart, laterEnd, item.at)
		if err := h.service.HandleWebhook(ctx, ev); err != nil {
			t.Fatalf("%s: %v", item.typ, err)
		}
		stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
		if stored.Status != item.status || stored.Plan != "plus" ||
			stored.CurrentPeriodEnd == nil || !stored.CurrentPeriodEnd.Equal(testPeriodEnd) {
			t.Fatalf("%s state = %+v", item.typ, stored)
		}
		if h.syncer.callCount() != 2 {
			t.Fatalf("%s must not extend or resync: calls=%d", item.typ, h.syncer.callCount())
		}
		projection := Project(stored, h.clock.now)
		if projection.Entitlements.Agents != 27 {
			t.Fatalf("%s projection = %+v", item.typ, projection)
		}
	}
	h.clock.now = testPeriodEnd.Add(time.Minute)
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce after past_due period end: %v", err)
	}
	stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if stored.Status != StatusExpired || h.syncer.callCount() != 4 {
		t.Fatalf("after expiry = %+v syncs=%d", stored, h.syncer.callCount())
	}
}

func TestSamePlanClearsPendingOrConflicts(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	activate(t, h, "hum_owner_1", "pro", testPeriodStart, testPeriodEnd)

	_, err := h.service.Upgrade(ctx, "hum_owner_1", "pro")
	wantAPIError(t, err, http.StatusConflict, "same_plan")

	if _, err := h.service.Upgrade(ctx, "hum_owner_1", "starter"); err != nil {
		t.Fatalf("downgrade: %v", err)
	}
	cleared, err := h.service.Upgrade(ctx, "hum_owner_1", "pro")
	if err != nil {
		t.Fatalf("clear pending with same plan: %v", err)
	}
	if cleared.PendingPlan != "" || len(h.provider.upgrades) != 0 {
		t.Fatalf("cleared pending = %+v upgrades=%d", cleared, len(h.provider.upgrades))
	}
	_, err = h.service.Upgrade(ctx, "hum_owner_1", "pro")
	wantAPIError(t, err, http.StatusConflict, "same_plan")

	// If the pending downgrade was already applied to Creem, selecting the
	// served plan reverts the provider schedule with proration-none.
	h2 := newTestHarness(t)
	activate(t, h2, "hum_owner_1", "pro", testPeriodStart, testPeriodEnd)
	if _, err := h2.service.Upgrade(ctx, "hum_owner_1", "starter"); err != nil {
		t.Fatalf("downgrade h2: %v", err)
	}
	h2.clock.now = testPeriodEnd.Add(-30 * time.Minute)
	if err := h2.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce h2: %v", err)
	}
	reverted, err := h2.service.Upgrade(ctx, "hum_owner_1", "pro")
	if err != nil {
		t.Fatalf("revert applied pending: %v", err)
	}
	if reverted.PendingPlan != "" || reverted.PendingDowngradeApplied {
		t.Fatalf("reverted = %+v", reverted)
	}
	if len(h2.provider.upgrades) != 2 {
		t.Fatalf("provider upgrades = %+v", h2.provider.upgrades)
	}
	if h2.provider.upgrades[1].productID != "prod_pro" || h2.provider.upgrades[1].behavior != provider.UpdateBehaviorProrationNone {
		t.Fatalf("revert call = %+v", h2.provider.upgrades[1])
	}
}

func TestSyncFailureReturns503AndReaperRetries(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	sub := mustCheckout(t, h, "hum_owner_1", "pro")
	h.syncer.failRemaining[TargetIdentity] = 1
	paid := eventFor(sub, "evt_paid_fail", "subscription.paid", "pro", "prod_pro", testPeriodStart, testPeriodEnd, testPeriodStart)
	err := h.service.HandleWebhook(ctx, paid)
	wantAPIError(t, err, http.StatusServiceUnavailable, "entitlement_sync_failed")

	stored, _, _ := h.store.GetSubscription(ctx, sub.ID)
	if stored.Status != StatusActive || stored.Plan != "pro" {
		t.Fatalf("state must persist despite sync failure: %+v", stored)
	}
	record := h.store.events["evt_paid_fail"]
	if record == nil || record.status != EventFailed || record.attempts != 1 {
		t.Fatalf("event after sync failure = %+v", record)
	}
	all := h.store.allSyncs()
	if len(all) != 2 {
		t.Fatalf("sync rows = %+v", all)
	}
	pendingCount := 0
	for _, item := range all {
		switch item.Target {
		case TargetIdentity:
			if item.SyncStatus != SyncPending || item.Attempts != 1 || item.LastError == "" {
				t.Fatalf("identity sync row = %+v", item)
			}
			pendingCount++
		case TargetMailbox:
			if item.SyncStatus != SyncSynced {
				t.Fatalf("mailbox sync row = %+v", item)
			}
		}
	}
	if pendingCount != 1 {
		t.Fatalf("pending rows = %d", pendingCount)
	}

	// Reaper retries the pending identity push.
	if err := h.service.ReapOnce(ctx); err != nil {
		t.Fatalf("ReapOnce retry: %v", err)
	}
	for _, item := range h.store.allSyncs() {
		if item.SyncStatus != SyncSynced {
			t.Fatalf("sync row after reaper = %+v", item)
		}
	}
	if h.syncer.callCount() != 3 {
		t.Fatalf("sync calls after retry = %d, want 3", h.syncer.callCount())
	}

	// Redelivery of the same event is acknowledged without more pushes.
	if err := h.service.HandleWebhook(ctx, paid); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if h.store.events["evt_paid_fail"].status != EventProcessed {
		t.Fatalf("event not processed after redelivery: %+v", h.store.events["evt_paid_fail"])
	}
	if h.syncer.callCount() != 3 {
		t.Fatalf("redelivery must not resync: calls=%d", h.syncer.callCount())
	}

	// Upgrade sync failure returns 503; retrying the same upgrade flushes the
	// pending push and returns the current subscription.
	h2 := newTestHarness(t)
	activate(t, h2, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	h2.syncer.failRemaining[TargetMailbox] = 1
	_, err = h2.service.Upgrade(ctx, "hum_owner_1", "pro")
	wantAPIError(t, err, http.StatusServiceUnavailable, "entitlement_sync_failed")
	stored2, _, _ := h2.store.GetLatestByOwner(ctx, "hum_owner_1")
	if stored2.Plan != "pro" {
		t.Fatalf("upgrade state must persist: %+v", stored2)
	}
	retried, err := h2.service.Upgrade(ctx, "hum_owner_1", "pro")
	if err != nil {
		t.Fatalf("retry upgrade after sync failure: %v", err)
	}
	if retried.Plan != "pro" {
		t.Fatalf("retried = %+v", retried)
	}
	for _, item := range h2.store.allSyncs() {
		if item.SyncStatus != SyncSynced {
			t.Fatalf("sync row after retry = %+v", item)
		}
	}
	_, err = h2.service.Upgrade(ctx, "hum_owner_1", "pro")
	wantAPIError(t, err, http.StatusConflict, "same_plan")
}

func TestPortalErrorsAndSuccess(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	activate(t, h, "hum_owner_1", "plus", testPeriodStart, testPeriodEnd)
	link, err := h.service.Portal(ctx, "hum_owner_1")
	if err != nil {
		t.Fatalf("Portal: %v", err)
	}
	if link != "https://portal.creem.test/cus_1" || len(h.provider.portals) != 1 || h.provider.portals[0] != "cus_1" {
		t.Fatalf("portal = %q calls=%+v", link, h.provider.portals)
	}
	_, err = h.service.Portal(ctx, "hum_missing")
	wantAPIError(t, err, http.StatusNotFound, "subscription_not_found")

	h2 := newTestHarness(t)
	mustCheckout(t, h2, "hum_owner_2", "starter")
	_, err = h2.service.Portal(ctx, "hum_owner_2")
	wantAPIError(t, err, http.StatusConflict, "billing_profile_unavailable")

	h3 := newTestHarness(t)
	activate(t, h3, "hum_owner_3", "starter", testPeriodStart, testPeriodEnd)
	h3.provider.portalFn = func(string) (string, error) {
		return "", &provider.CreemAPIError{Status: 500, Message: "boom"}
	}
	_, err = h3.service.Portal(ctx, "hum_owner_3")
	wantAPIError(t, err, http.StatusBadGateway, "provider_portal_failed")
}

func decodeBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	return body
}

func TestEntitlementClientBodiesHeadersAndValidation(t *testing.T) {
	var (
		identityAuth, mailboxAuth string
		identityPath, mailboxPath string
		identityBody, mailboxBody map[string]any
	)
	identityServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identityAuth = r.Header.Get("Authorization")
		identityPath = r.Method + " " + r.URL.Path
		identityBody = decodeBody(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"entitlement":{"status":"active"},"effective_agent_limit":15,"suspended_agents":[]}`))
	}))
	defer identityServer.Close()
	mailboxServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mailboxAuth = r.Header.Get("Authorization")
		mailboxPath = r.Method + " " + r.URL.Path
		mailboxBody = decodeBody(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"entitlement":{"status":"active"}}`))
	}))
	defer mailboxServer.Close()

	client, err := NewEntitlementClient(identityServer.URL, "identity-secret", mailboxServer.URL, "mailbox-secret", nil)
	if err != nil {
		t.Fatalf("NewEntitlementClient: %v", err)
	}
	base := SyncDesired{
		SubscriptionID: "ssub_0123456789abcdef0123456789abcdef",
		OwnerAccountID: "hum_owner_1",
		Plan:           "starter",
		Seats:          12,
		Status:         EntitlementActive,
		StartsAt:       testPeriodStart,
		ExpiresAt:      testPeriodEnd,
	}
	identity := desiredForTarget(TargetIdentity, base)
	mailbox := desiredForTarget(TargetMailbox, base)
	if err := client.Sync(context.Background(), TargetIdentity, identity); err != nil {
		t.Fatalf("identity sync: %v", err)
	}
	if err := client.Sync(context.Background(), TargetMailbox, mailbox); err != nil {
		t.Fatalf("mailbox sync: %v", err)
	}
	if identityAuth != "Bearer identity-secret" || identityPath != "POST /internal/entitlements/agents" {
		t.Fatalf("identity request auth/path = %q/%q", identityAuth, identityPath)
	}
	if mailboxAuth != "Bearer mailbox-secret" || mailboxPath != "POST /internal/owner-plan" {
		t.Fatalf("mailbox request auth/path = %q/%q", mailboxAuth, mailboxPath)
	}
	wantIdentityKeys := []string{"owner_account_id", "subscription_id", "agent_seats", "status", "starts_at", "expires_at", "idempotency_key"}
	if len(identityBody) != len(wantIdentityKeys) {
		t.Fatalf("identity body keys = %+v", identityBody)
	}
	for _, key := range wantIdentityKeys {
		if _, present := identityBody[key]; !present {
			t.Fatalf("identity body missing %s: %+v", key, identityBody)
		}
	}
	if identityBody["owner_account_id"] != "hum_owner_1" || identityBody["subscription_id"] != base.SubscriptionID ||
		fmt.Sprint(identityBody["agent_seats"]) != "12" || identityBody["status"] != "active" ||
		identityBody["starts_at"] != "2026-01-01T00:00:00Z" || identityBody["expires_at"] != "2026-02-01T00:00:00Z" ||
		identityBody["idempotency_key"] != identity.IdempotencyKey {
		t.Fatalf("identity body = %+v", identityBody)
	}
	wantMailboxKeys := []string{"owner_account_id", "subscription_id", "mailbox_seats", "status", "starts_at", "expires_at", "idempotency_key"}
	if len(mailboxBody) != len(wantMailboxKeys) {
		t.Fatalf("mailbox body keys = %+v", mailboxBody)
	}
	for _, key := range wantMailboxKeys {
		if _, present := mailboxBody[key]; !present {
			t.Fatalf("mailbox body missing %s: %+v", key, mailboxBody)
		}
	}
	if fmt.Sprint(mailboxBody["mailbox_seats"]) != "12" || mailboxBody["idempotency_key"] != mailbox.IdempotencyKey {
		t.Fatalf("mailbox body = %+v", mailboxBody)
	}

	// Deterministic keys differ across targets and states.
	if identity.IdempotencyKey != desiredForTarget(TargetIdentity, base).IdempotencyKey {
		t.Fatal("sync key must be deterministic")
	}
	otherSeats := base
	otherSeats.Seats = 27
	if identity.IdempotencyKey == desiredForTarget(TargetIdentity, otherSeats).IdempotencyKey {
		t.Fatal("seat change must change the key")
	}
	revoked := base
	revoked.Seats = 0
	revoked.Status = EntitlementRevoked
	if identity.IdempotencyKey == desiredForTarget(TargetIdentity, revoked).IdempotencyKey {
		t.Fatal("revoked state must change the key")
	}

	// Non-2xx and 2xx-without-entitlement are failures, never success.
	assertSyncFails := func(t *testing.T, server *httptest.Server, target string, token string) {
		t.Helper()
		badClient, err := NewEntitlementClient(identityServer.URL, "identity-secret", mailboxServer.URL, "mailbox-secret", nil)
		if err != nil {
			t.Fatalf("client: %v", err)
		}
		if target == TargetMailbox {
			badClient.mailboxURL = server.URL
			badClient.mailboxToken = token
		} else {
			badClient.identityURL = server.URL
			badClient.identityToken = token
		}
		desired := base
		desired.Target = target
		desired.IdempotencyKey = syncKey(target, desired)
		syncErr := badClient.Sync(context.Background(), target, desired)
		if syncErr == nil {
			t.Fatal("sync must fail")
		}
		if strings.Contains(syncErr.Error(), token) {
			t.Fatalf("sync error leaked token: %v", syncErr)
		}
	}
	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer errorServer.Close()
	assertSyncFails(t, errorServer, TargetIdentity, "identity-secret")
	assertSyncFails(t, errorServer, TargetMailbox, "mailbox-secret")

	noEntitlementServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer noEntitlementServer.Close()
	assertSyncFails(t, noEntitlementServer, TargetIdentity, "identity-secret")
	assertSyncFails(t, noEntitlementServer, TargetMailbox, "mailbox-secret")

	if _, err := NewEntitlementClient("ftp://oauth", "a", "http://mailbox", "b", nil); err == nil {
		t.Fatal("invalid identity URL must fail")
	}
	if _, err := NewEntitlementClient("http://auth", "", "http://mailbox", "b", nil); err == nil {
		t.Fatal("missing identity token must fail")
	}
}
