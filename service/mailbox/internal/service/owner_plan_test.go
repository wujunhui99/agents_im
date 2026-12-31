package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	testPlanOwnerInternal = "hum_test_plan_owner_internal"
	testPlanOwnerPublic   = "hum_test_plan_owner_public"
)

func intPtr(value int) *int {
	return &value
}

func activePlanRequest(ownerPublic string, seats int, key string) OwnerPlanRequest {
	return OwnerPlanRequest{
		OwnerAccountID: ownerPublic,
		SubscriptionID: "sub_plan_test_1",
		MailboxSeats:   intPtr(seats),
		Status:         OwnerPlanStatusActive,
		StartsAt:       testNow.Add(-time.Hour).Format(time.RFC3339Nano),
		ExpiresAt:      testNow.Add(30 * 24 * time.Hour).Format(time.RFC3339Nano),
		IdempotencyKey: key,
	}
}

func seedActiveOwnerPlan(store *fakeStore, ownerID string, seats int, starts, expires time.Time, key string) {
	store.seedOwnerPlan(OwnerPlanEntitlement{
		OwnerAccountID: ownerID,
		SubscriptionID: "sub_seed_" + key,
		MailboxSeats:   seats,
		Status:         OwnerPlanStatusActive,
		StartsAt:       starts,
		ExpiresAt:      expires,
		IdempotencyKey: key,
	})
}

func seedActiveGrant(store *fakeStore, agentID string, quantity int, key string, starts, expires time.Time) {
	store.seedGrant(QuotaGrant{
		AgentID:        agentID,
		Quantity:       quantity,
		Source:         "mailpay",
		OrderID:        "mord_" + key,
		OrderLineID:    "line_1",
		StartsAt:       starts,
		ExpiresAt:      expires,
		IdempotencyKey: key,
	})
}

func statusOf(mailboxes []Mailbox, id uuid.UUID) string {
	for _, mailbox := range mailboxes {
		if mailbox.ID == id {
			return mailbox.Status
		}
	}
	return ""
}

func TestOwnerPlanSeatsZeroKeepsBehaviorUnchanged(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)

	free, err := svc.Claim(ctx, testAgentA, "plan-zero-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.OwnerPlanQuantity != 0 || free.Quota.OwnerPlanAllocated != 0 {
		t.Fatalf("free claim without plan = %#v quota=%#v err=%v", free.Mailbox, free.Quota, err)
	}
	// No plan: a paid domain still requires purchased capacity.
	_, err = svc.Claim(ctx, testAgentA, "plan-zero-paid", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	// An active plan with 0 seats is equivalent to no plan.
	seedActiveOwnerPlan(store, testOwner, 0, testNow.Add(-time.Hour), testNow.Add(time.Hour), "plan_zero")
	_, err = svc.Claim(ctx, testAgentA, "plan-zero-paid", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	quota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil {
		t.Fatalf("GetQuota: %v", err)
	}
	if quota.BaseQuantity != 1 || quota.PurchasedQuantity != 0 || quota.ServiceCapacity != 1 ||
		quota.UsedQuantity != 1 || quota.AvailableQuantity != 0 || quota.OverQuota != 0 ||
		quota.OwnerPlanQuantity != 0 || quota.OwnerPlanAllocated != 0 {
		t.Fatalf("quota with 0-seat plan = %#v", quota)
	}
}

func TestOwnerPlanPartialClaimsAndExpiry(t *testing.T) {
	store := newFakeStore(testNow)
	current := testNow
	svc := New(store, Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return current },
	})
	ctx := context.Background()
	store.seedOwner(testAgentA, testPlanOwnerInternal)
	store.seedHuman(testPlanOwnerPublic, testPlanOwnerInternal)
	expires := testNow.Add(24 * time.Hour)
	seedActiveOwnerPlan(store, testPlanOwnerInternal, 2, testNow.Add(-time.Hour), expires, "plan_partial")

	free, err := svc.Claim(ctx, testAgentA, "plan-partial-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.OwnerPlanQuantity != 2 || free.Quota.OwnerPlanAllocated != 0 ||
		free.Quota.ServiceCapacity != 1 || free.Quota.PurchasedQuantity != 0 {
		t.Fatalf("free claim with plan = %#v quota=%#v err=%v", free.Mailbox, free.Quota, err)
	}

	firstPaid, err := svc.Claim(ctx, testAgentA, "plan-partial-paid1", "agtim.io")
	if err != nil || firstPaid.Mailbox.IsFree || firstPaid.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("first plan paid claim = %#v err=%v", firstPaid.Mailbox, err)
	}
	if firstPaid.Quota.BaseQuantity != 1 || firstPaid.Quota.PurchasedQuantity != 1 ||
		firstPaid.Quota.ServiceCapacity != 2 || firstPaid.Quota.UsedQuantity != 2 ||
		firstPaid.Quota.OwnerPlanQuantity != 2 || firstPaid.Quota.OwnerPlanAllocated != 1 {
		t.Fatalf("quota after first plan paid claim = %#v", firstPaid.Quota)
	}
	secondPaid, err := svc.Claim(ctx, testAgentA, "plan-partial-paid2", "agtim.io")
	if err != nil || secondPaid.Mailbox.IsFree || secondPaid.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("second plan paid claim = %#v err=%v", secondPaid.Mailbox, err)
	}
	if secondPaid.Quota.PurchasedQuantity != 2 || secondPaid.Quota.ServiceCapacity != 3 ||
		secondPaid.Quota.UsedQuantity != 3 || secondPaid.Quota.OwnerPlanAllocated != 2 ||
		secondPaid.Quota.OverQuota != 0 || secondPaid.Quota.AvailableQuantity != 0 {
		t.Fatalf("quota after second plan paid claim = %#v", secondPaid.Quota)
	}
	// Plan seats are exhausted: a third paid claim is rejected.
	_, err = svc.Claim(ctx, testAgentA, "plan-partial-paid3", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	ownerQuota, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota: %v", err)
	}
	if ownerQuota.OwnerAccountID != testPlanOwnerPublic || ownerQuota.PlanSeats != 2 ||
		ownerQuota.PlanStatus != OwnerPlanStatusActive || !ownerQuota.PlanExpiresAt.Equal(expires) ||
		ownerQuota.BaseQuantity != 1 || ownerQuota.PurchasedQuantity != 2 ||
		ownerQuota.ServiceCapacity != 3 || ownerQuota.UsedQuantity != 3 ||
		ownerQuota.AvailableQuantity != 0 || ownerQuota.OverQuota != 0 {
		t.Fatalf("owner quota = %#v", ownerQuota)
	}

	// Expiry removes plan capacity: overflow mailboxes become read_only while
	// usage and history stay intact.
	current = expires.Add(time.Minute)
	store.now = current
	expiredQuota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil {
		t.Fatalf("GetQuota after expiry: %v", err)
	}
	if expiredQuota.OwnerPlanQuantity != 0 || expiredQuota.OwnerPlanAllocated != 0 ||
		expiredQuota.PurchasedQuantity != 0 || expiredQuota.ServiceCapacity != 1 ||
		expiredQuota.UsedQuantity != 3 || expiredQuota.OverQuota != 2 ||
		expiredQuota.AvailableQuantity != 0 {
		t.Fatalf("quota after plan expiry = %#v", expiredQuota)
	}
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(list.Mailboxes) != 3 {
		t.Fatalf("ListMailboxes after expiry = %#v err=%v", list, err)
	}
	for i, mailbox := range list.Mailboxes {
		want := MailboxStatusReadOnly
		if i == 0 {
			want = MailboxStatusActive
		}
		if mailbox.Status != want {
			t.Fatalf("mailbox %d status = %q, want %q", i, mailbox.Status, want)
		}
	}
	ownerAfterExpiry, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota after expiry: %v", err)
	}
	if ownerAfterExpiry.PlanSeats != 0 || ownerAfterExpiry.PlanStatus != "expired" ||
		ownerAfterExpiry.PurchasedQuantity != 0 || ownerAfterExpiry.ServiceCapacity != 1 ||
		ownerAfterExpiry.UsedQuantity != 3 || ownerAfterExpiry.OverQuota != 2 {
		t.Fatalf("owner quota after expiry = %#v", ownerAfterExpiry)
	}
	// Paid claims are denied again after expiry.
	_, err = svc.Claim(ctx, testAgentA, "plan-partial-after", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
}

func TestOwnerPlanStacksWithAgentGrantsAndGrantsUsedFirst(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testPlanOwnerInternal)
	seedActiveOwnerPlan(store, testPlanOwnerInternal, 2, testNow.Add(-time.Hour), testNow.Add(24*time.Hour), "plan_stack")
	seedActiveGrant(store, testAgentA, 2, "grant_stack", testNow.Add(-time.Hour), testNow.Add(24*time.Hour))

	free, err := svc.Claim(ctx, testAgentA, "stack-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.OwnerPlanAllocated != 0 || free.Quota.PurchasedQuantity != 2 {
		t.Fatalf("stack free claim = %#v quota=%#v err=%v", free.Mailbox, free.Quota, err)
	}
	// Two extra mailboxes are backed by the Agent grant first; plan seats stay
	// unallocated.
	for i, prefix := range []string{"stack-grant1", "stack-grant2"} {
		res, err := svc.Claim(ctx, testAgentA, prefix, "agtim.io")
		if err != nil || res.Mailbox.Status != MailboxStatusActive || res.Quota.OwnerPlanAllocated != 0 {
			t.Fatalf("grant-backed claim %d = %#v quota=%#v err=%v", i, res.Mailbox, res.Quota, err)
		}
		if res.Quota.PurchasedQuantity != 2 || res.Quota.ServiceCapacity != 3 {
			t.Fatalf("grant-backed claim %d quota = %#v", i, res.Quota)
		}
	}
	// The next two mailboxes overflow onto the plan seats.
	for i, prefix := range []string{"stack-plan1", "stack-plan2"} {
		res, err := svc.Claim(ctx, testAgentA, prefix, "agtim.io")
		if err != nil || res.Mailbox.Status != MailboxStatusActive {
			t.Fatalf("plan-backed claim %d = %#v err=%v", i, res.Mailbox, err)
		}
		wantAllocated := i + 1
		if res.Quota.OwnerPlanQuantity != 2 || res.Quota.OwnerPlanAllocated != wantAllocated ||
			res.Quota.PurchasedQuantity != 2+wantAllocated || res.Quota.ServiceCapacity != 1+2+wantAllocated {
			t.Fatalf("plan-backed claim %d quota = %#v", i, res.Quota)
		}
	}
	_, err = svc.Claim(ctx, testAgentA, "stack-denied", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	// GrantResult uses the same owner-aware snapshot: a new Agent grant raises
	// dedicated capacity and frees one previously plan-allocated overflow seat.
	grantResult, err := svc.CreateGrant(ctx, GrantRequest{
		AgentID:        testAgentA,
		Quantity:       1,
		Source:         "mailpay",
		OrderID:        "mord_stack_extra",
		OrderLineID:    "line_1",
		StartsAt:       testNow.Add(-time.Minute).Format(time.RFC3339Nano),
		ExpiresAt:      testNow.Add(24 * time.Hour).Format(time.RFC3339Nano),
		IdempotencyKey: "grant_stack_extra",
	})
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if grantResult.Quota.OwnerPlanQuantity != 2 || grantResult.Quota.OwnerPlanAllocated != 1 ||
		grantResult.Quota.PurchasedQuantity != 4 || grantResult.Quota.ServiceCapacity != 5 ||
		grantResult.Quota.UsedQuantity != 5 || grantResult.Quota.OverQuota != 0 {
		t.Fatalf("GrantResult quota = %#v", grantResult.Quota)
	}
}

func TestOwnerPlanGlobalOverflowAllocationAcrossAgents(t *testing.T) {
	store := newFakeStore(testNow)
	current := testNow
	svc := New(store, Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return current },
	})
	ctx := context.Background()
	store.seedOwner(testAgentA, testPlanOwnerInternal)
	store.seedOwner(testAgentB, testPlanOwnerInternal)
	store.seedHuman(testPlanOwnerPublic, testPlanOwnerInternal)
	store.seedQuotaSubject(testAgentA, 1)
	store.seedQuotaSubject(testAgentB, 1)
	seedActiveOwnerPlan(store, testPlanOwnerInternal, 2, testNow.Add(-time.Hour), testNow.Add(time.Hour), "plan_global")
	// A has one active Agent grant => dedicated capacity 2 (base 1 + grant 1).
	seedActiveGrant(store, testAgentA, 1, "grant_global_a", testNow.Add(-time.Hour), testNow.Add(24*time.Hour))

	// A: two local mailboxes + two overflow mailboxes.
	a0 := addOwnedMailbox(store, testAgentA, testPlanOwnerInternal, "global-a0", "agtim.io", true, false, testNow.Add(-10*time.Hour))
	a1 := addOwnedMailbox(store, testAgentA, testPlanOwnerInternal, "global-a1", "agtim.io", false, false, testNow.Add(-9*time.Hour))
	a2 := addOwnedMailbox(store, testAgentA, testPlanOwnerInternal, "global-a2", "agtim.io", false, false, testNow.Add(-8*time.Hour))
	a3 := addOwnedMailbox(store, testAgentA, testPlanOwnerInternal, "global-a3", "agtim.io", false, false, testNow.Add(-3*time.Hour))
	// B: one local mailbox + two overflow mailboxes interleaved with A's.
	b0 := addOwnedMailbox(store, testAgentB, testPlanOwnerInternal, "global-b0", "agtim.io", true, false, testNow.Add(-95*time.Hour/10))
	b1 := addOwnedMailbox(store, testAgentB, testPlanOwnerInternal, "global-b1", "agtim.io", false, false, testNow.Add(-7*time.Hour))
	b2 := addOwnedMailbox(store, testAgentB, testPlanOwnerInternal, "global-b2", "agtim.io", false, false, testNow.Add(-6*time.Hour))

	listA, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes A: %v", err)
	}
	wantA := map[uuid.UUID]string{
		a0.ID: MailboxStatusActive,
		a1.ID: MailboxStatusActive,
		a2.ID: MailboxStatusActive, // global overflow #1 (oldest)
		a3.ID: MailboxStatusReadOnly,
	}
	for _, mailbox := range listA.Mailboxes {
		if wantA[mailbox.ID] != mailbox.Status {
			t.Fatalf("A mailbox %s status = %q, want %q", mailbox.Address, mailbox.Status, wantA[mailbox.ID])
		}
	}
	if listA.Quota.OwnerPlanQuantity != 2 || listA.Quota.OwnerPlanAllocated != 1 ||
		listA.Quota.PurchasedQuantity != 2 || listA.Quota.ServiceCapacity != 3 ||
		listA.Quota.UsedQuantity != 4 || listA.Quota.OverQuota != 1 ||
		listA.Quota.AvailableQuantity != 0 {
		t.Fatalf("A quota = %#v", listA.Quota)
	}

	listB, err := svc.ListMailboxes(ctx, testAgentB)
	if err != nil {
		t.Fatalf("ListMailboxes B: %v", err)
	}
	wantB := map[uuid.UUID]string{
		b0.ID: MailboxStatusActive,
		b1.ID: MailboxStatusActive, // global overflow #2
		b2.ID: MailboxStatusReadOnly,
	}
	for _, mailbox := range listB.Mailboxes {
		if wantB[mailbox.ID] != mailbox.Status {
			t.Fatalf("B mailbox %s status = %q, want %q", mailbox.Address, mailbox.Status, wantB[mailbox.ID])
		}
	}
	if listB.Quota.OwnerPlanQuantity != 2 || listB.Quota.OwnerPlanAllocated != 1 ||
		listB.Quota.PurchasedQuantity != 1 || listB.Quota.ServiceCapacity != 2 ||
		listB.Quota.UsedQuantity != 3 || listB.Quota.OverQuota != 1 ||
		listB.Quota.AvailableQuantity != 0 {
		t.Fatalf("B quota = %#v", listB.Quota)
	}

	ownerQuota, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota: %v", err)
	}
	if ownerQuota.BaseQuantity != 2 || ownerQuota.PurchasedQuantity != 3 ||
		ownerQuota.ServiceCapacity != 5 || ownerQuota.UsedQuantity != 7 ||
		ownerQuota.AvailableQuantity != 0 || ownerQuota.OverQuota != 2 ||
		ownerQuota.PlanSeats != 2 || ownerQuota.PlanStatus != OwnerPlanStatusActive {
		t.Fatalf("owner quota = %#v", ownerQuota)
	}

	// Plan expiry turns every overflow mailbox read_only but keeps data/usage.
	current = testNow.Add(2 * time.Hour)
	store.now = current
	expiredA, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes A after expiry: %v", err)
	}
	if statusOf(expiredA.Mailboxes, a2.ID) != MailboxStatusReadOnly ||
		statusOf(expiredA.Mailboxes, a3.ID) != MailboxStatusReadOnly ||
		statusOf(expiredA.Mailboxes, a0.ID) != MailboxStatusActive ||
		statusOf(expiredA.Mailboxes, a1.ID) != MailboxStatusActive {
		t.Fatalf("A statuses after expiry = %#v", expiredA.Mailboxes)
	}
	if expiredA.Quota.OwnerPlanQuantity != 0 || expiredA.Quota.OwnerPlanAllocated != 0 ||
		expiredA.Quota.PurchasedQuantity != 1 || expiredA.Quota.ServiceCapacity != 2 ||
		expiredA.Quota.UsedQuantity != 4 || expiredA.Quota.OverQuota != 2 {
		t.Fatalf("A quota after expiry = %#v", expiredA.Quota)
	}
	expiredB, err := svc.ListMailboxes(ctx, testAgentB)
	if err != nil {
		t.Fatalf("ListMailboxes B after expiry: %v", err)
	}
	if statusOf(expiredB.Mailboxes, b1.ID) != MailboxStatusReadOnly ||
		statusOf(expiredB.Mailboxes, b2.ID) != MailboxStatusReadOnly ||
		statusOf(expiredB.Mailboxes, b0.ID) != MailboxStatusActive {
		t.Fatalf("B statuses after expiry = %#v", expiredB.Mailboxes)
	}
	if expiredB.Quota.OwnerPlanQuantity != 0 || expiredB.Quota.OwnerPlanAllocated != 0 ||
		expiredB.Quota.ServiceCapacity != 1 || expiredB.Quota.OverQuota != 2 {
		t.Fatalf("B quota after expiry = %#v", expiredB.Quota)
	}
	ownerAfter, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota after expiry: %v", err)
	}
	if ownerAfter.PlanSeats != 0 || ownerAfter.PlanStatus != "expired" ||
		ownerAfter.PurchasedQuantity != 1 || ownerAfter.ServiceCapacity != 3 ||
		ownerAfter.UsedQuantity != 7 || ownerAfter.OverQuota != 4 {
		t.Fatalf("owner quota after expiry = %#v", ownerAfter)
	}
}

func TestUpsertOwnerPlanValidationAndIdempotency(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	const otherPublic = "hum_test_plan_owner_other_public"
	const otherInternal = "hum_test_plan_owner_other_internal"
	store.seedHuman(testPlanOwnerPublic, testPlanOwnerInternal)
	store.seedHuman(otherPublic, otherInternal)

	request := activePlanRequest(testPlanOwnerPublic, 12, "plan_key_1")
	result, err := svc.UpsertOwnerPlan(ctx, request)
	if err != nil {
		t.Fatalf("UpsertOwnerPlan: %v", err)
	}
	if result.Entitlement.OwnerAccountID != testPlanOwnerPublic ||
		result.Entitlement.MailboxSeats != 12 {
		t.Fatalf("entitlement view = %#v", result.Entitlement)
	}
	if result.Entitlement.SubscriptionID != request.SubscriptionID ||
		result.Entitlement.Status != OwnerPlanStatusActive ||
		result.Entitlement.IdempotencyKey != "plan_key_1" ||
		!result.Entitlement.UpdatedAt.Equal(testNow) ||
		!result.Entitlement.StartsAt.Equal(testNow.Add(-time.Hour)) ||
		!result.Entitlement.ExpiresAt.Equal(testNow.Add(30*24*time.Hour)) {
		t.Fatalf("entitlement view fields = %#v", result.Entitlement)
	}
	stored, ok := store.ownerPlans[testPlanOwnerInternal]
	if !ok || stored.OwnerAccountID != testPlanOwnerInternal || stored.MailboxSeats != 12 {
		t.Fatalf("stored entitlement = %#v ok=%v", stored, ok)
	}
	if len(store.ownerPlans) != 1 {
		t.Fatalf("stored plans = %d, want 1", len(store.ownerPlans))
	}

	// Same idempotency key and payload is an idempotent success.
	retry, err := svc.UpsertOwnerPlan(ctx, request)
	if err != nil || retry.Entitlement != result.Entitlement {
		t.Fatalf("idempotent retry = %#v err=%v, want %#v", retry, err, result)
	}
	if len(store.ownerPlans) != 1 {
		t.Fatalf("idempotent retry added a second plan")
	}

	// Same key with a different payload conflicts.
	conflictingSeats := activePlanRequest(testPlanOwnerPublic, 27, "plan_key_1")
	_, err = svc.UpsertOwnerPlan(ctx, conflictingSeats)
	requireServiceError(t, err, CodeAlreadyExists, "idempotency_key")
	// Same key for a different owner is also a conflict.
	otherOwnerSameKey := activePlanRequest(otherPublic, 12, "plan_key_1")
	_, err = svc.UpsertOwnerPlan(ctx, otherOwnerSameKey)
	requireServiceError(t, err, CodeAlreadyExists, "idempotency_key")
	if store.ownerPlans[testPlanOwnerInternal].MailboxSeats != 12 || len(store.ownerPlans) != 1 {
		t.Fatalf("conflict mutated stored plans = %#v", store.ownerPlans)
	}

	// A new key updates the owner's single row (one active subscription per owner).
	updated, err := svc.UpsertOwnerPlan(ctx, activePlanRequest(testPlanOwnerPublic, 27, "plan_key_2"))
	if err != nil || updated.Entitlement.MailboxSeats != 27 || updated.Entitlement.IdempotencyKey != "plan_key_2" {
		t.Fatalf("updated entitlement = %#v err=%v", updated, err)
	}
	if len(store.ownerPlans) != 1 || store.ownerPlans[testPlanOwnerInternal].MailboxSeats != 27 {
		t.Fatalf("updated stored plans = %#v", store.ownerPlans)
	}
	ownerQuota, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil || ownerQuota.PlanSeats != 27 || ownerQuota.PlanStatus != OwnerPlanStatusActive {
		t.Fatalf("owner quota after update = %#v err=%v", ownerQuota, err)
	}

	// Revoking sets effective seats to zero while keeping the expiry in plan.
	revoked := OwnerPlanRequest{
		OwnerAccountID: testPlanOwnerPublic,
		SubscriptionID: "sub_plan_test_1",
		MailboxSeats:   intPtr(0),
		Status:         OwnerPlanStatusRevoked,
		StartsAt:       testNow.Add(-time.Hour).Format(time.RFC3339Nano),
		ExpiresAt:      testNow.Add(30 * 24 * time.Hour).Format(time.RFC3339Nano),
		IdempotencyKey: "plan_key_3",
	}
	if _, err := svc.UpsertOwnerPlan(ctx, revoked); err != nil {
		t.Fatalf("revoke owner plan: %v", err)
	}
	revokedQuota, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil || revokedQuota.PlanSeats != 0 || revokedQuota.PlanStatus != OwnerPlanStatusRevoked ||
		!revokedQuota.PlanExpiresAt.Equal(testNow.Add(30*24*time.Hour)) || revokedQuota.PurchasedQuantity != 0 {
		t.Fatalf("owner quota after revoke = %#v err=%v", revokedQuota, err)
	}

	// Validation failures never touch storage.
	base := activePlanRequest(testPlanOwnerPublic, 12, "plan_key_valid")
	cases := []struct {
		name   string
		mutate func(*OwnerPlanRequest)
		field  string
	}{
		{name: "invalid owner shape", mutate: func(r *OwnerPlanRequest) { r.OwnerAccountID = "agt_not_human" }, field: "owner_account_id"},
		{name: "missing owner", mutate: func(r *OwnerPlanRequest) { r.OwnerAccountID = "" }, field: "owner_account_id"},
		{name: "missing subscription", mutate: func(r *OwnerPlanRequest) { r.SubscriptionID = "  " }, field: "subscription_id"},
		{name: "missing seats", mutate: func(r *OwnerPlanRequest) { r.MailboxSeats = nil }, field: "mailbox_seats"},
		{name: "negative seats", mutate: func(r *OwnerPlanRequest) { r.MailboxSeats = intPtr(-1) }, field: "mailbox_seats"},
		{name: "too many seats", mutate: func(r *OwnerPlanRequest) { r.MailboxSeats = intPtr(OwnerPlanMaxSeats + 1) }, field: "mailbox_seats"},
		{name: "invalid status", mutate: func(r *OwnerPlanRequest) { r.Status = "paused" }, field: "status"},
		{name: "bad starts_at", mutate: func(r *OwnerPlanRequest) { r.StartsAt = "not-a-time" }, field: "starts_at"},
		{name: "bad expires_at", mutate: func(r *OwnerPlanRequest) { r.ExpiresAt = "not-a-time" }, field: "expires_at"},
		{name: "expires before starts", mutate: func(r *OwnerPlanRequest) { r.ExpiresAt = r.StartsAt }, field: "expires_at"},
		{name: "missing idempotency", mutate: func(r *OwnerPlanRequest) { r.IdempotencyKey = "" }, field: "idempotency_key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.mutate(&req)
			_, err := svc.UpsertOwnerPlan(ctx, req)
			requireServiceError(t, err, CodeInvalidArgument, tc.field)
		})
	}
	// Unknown but well-formed owner is NOT_FOUND.
	_, err = svc.UpsertOwnerPlan(ctx, activePlanRequest("hum_test_unknown_owner", 12, "plan_unknown"))
	requireServiceError(t, err, CodeNotFound, "")
	// Max seats is accepted.
	if _, err := svc.UpsertOwnerPlan(ctx, activePlanRequest(testPlanOwnerPublic, OwnerPlanMaxSeats, "plan_key_max")); err != nil {
		t.Fatalf("max seats upsert: %v", err)
	}
	if store.ownerPlans[testPlanOwnerInternal].MailboxSeats != OwnerPlanMaxSeats {
		t.Fatalf("max seats stored = %d", store.ownerPlans[testPlanOwnerInternal].MailboxSeats)
	}

	// GetOwnerPlanQuota validation and no-plan shape.
	_, err = svc.GetOwnerPlanQuota(ctx, "")
	requireServiceError(t, err, CodeInvalidArgument, "owner_account_id")
	_, err = svc.GetOwnerPlanQuota(ctx, "agt_not_human")
	requireServiceError(t, err, CodeInvalidArgument, "owner_account_id")
	_, err = svc.GetOwnerPlanQuota(ctx, "hum_test_unknown_owner")
	requireServiceError(t, err, CodeNotFound, "")

	noPlanInternal := "hum_test_noplan_internal"
	noPlanPublic := "hum_test_noplan_public"
	store.seedHuman(noPlanPublic, noPlanInternal)
	store.seedOwner(testAgentA, noPlanInternal)
	store.seedQuotaSubject(testAgentA, 1)
	addOwnedMailbox(store, testAgentA, noPlanInternal, "noplan-a", "agtsi.xyz", true, true, testNow.Add(-time.Hour))
	noPlan, err := svc.GetOwnerPlanQuota(ctx, noPlanPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota no plan: %v", err)
	}
	if noPlan.PlanSeats != 0 || noPlan.PlanStatus != "none" || !noPlan.PlanExpiresAt.IsZero() ||
		noPlan.BaseQuantity != 1 || noPlan.PurchasedQuantity != 0 || noPlan.UsedQuantity != 1 ||
		noPlan.ServiceCapacity != 1 || noPlan.AvailableQuantity != 0 || noPlan.OverQuota != 0 {
		t.Fatalf("no-plan owner quota = %#v", noPlan)
	}
}
