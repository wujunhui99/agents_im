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

func seedActiveGrant(store *fakeStore, ownerID string, quantity int, key string, starts, expires time.Time) {
	store.seedGrant(QuotaGrant{
		OwnerAccountID: ownerID,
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
	// No plan: a paid-only domain still requires purchased capacity.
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
	if quota.BaseQuantity != 3 || quota.PurchasedQuantity != 0 || quota.ServiceCapacity != 3 ||
		quota.UsedQuantity != 1 || quota.AvailableQuantity != 2 || quota.OverQuota != 0 ||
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
	if err != nil || !free.Mailbox.IsFree || free.Quota.OwnerPlanQuantity != 2 ||
		free.Quota.OwnerPlanAllocated != 2 || free.Quota.ServiceCapacity != 5 ||
		free.Quota.PurchasedQuantity != 2 {
		t.Fatalf("free claim with plan = %#v quota=%#v err=%v", free.Mailbox, free.Quota, err)
	}
	for i, prefix := range []string{"plan-partial-paid1", "plan-partial-paid2", "plan-partial-paid3", "plan-partial-paid4"} {
		res, err := svc.Claim(ctx, testAgentA, prefix, "agtim.io")
		if err != nil || res.Mailbox.IsFree || res.Mailbox.Status != MailboxStatusActive {
			t.Fatalf("plan paid claim %d = %#v err=%v", i, res.Mailbox, err)
		}
		if res.Quota.UsedQuantity != i+2 || res.Quota.OwnerPlanQuantity != 2 ||
			res.Quota.OwnerPlanAllocated != 2 || res.Quota.PurchasedQuantity != 2 ||
			res.Quota.ServiceCapacity != 5 {
			t.Fatalf("quota after plan claim %d = %#v", i, res.Quota)
		}
	}
	if _, err := svc.Claim(ctx, testAgentA, "plan-partial-paid5", "agtim.io"); err == nil {
		t.Fatalf("claim beyond plan capacity should fail")
	}

	ownerQuota, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota: %v", err)
	}
	if ownerQuota.OwnerAccountID != testPlanOwnerPublic || ownerQuota.PlanSeats != 2 ||
		ownerQuota.PlanStatus != OwnerPlanStatusActive || !ownerQuota.PlanExpiresAt.Equal(expires) ||
		ownerQuota.BaseQuantity != 3 || ownerQuota.PurchasedQuantity != 2 ||
		ownerQuota.ServiceCapacity != 5 || ownerQuota.UsedQuantity != 5 ||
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
		expiredQuota.PurchasedQuantity != 0 || expiredQuota.ServiceCapacity != 3 ||
		expiredQuota.UsedQuantity != 5 || expiredQuota.OverQuota != 2 ||
		expiredQuota.AvailableQuantity != 0 {
		t.Fatalf("quota after plan expiry = %#v", expiredQuota)
	}
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(list.Mailboxes) != 5 {
		t.Fatalf("ListMailboxes after expiry = %#v err=%v", list, err)
	}
	active := 0
	for _, mailbox := range list.Mailboxes {
		if mailbox.Status == MailboxStatusActive {
			active++
		}
	}
	if active != 3 {
		t.Fatalf("active mailboxes after expiry = %d, want 3", active)
	}
	ownerAfterExpiry, err := svc.GetOwnerPlanQuota(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota after expiry: %v", err)
	}
	if ownerAfterExpiry.PlanSeats != 0 || ownerAfterExpiry.PlanStatus != "expired" ||
		ownerAfterExpiry.PurchasedQuantity != 0 || ownerAfterExpiry.ServiceCapacity != 3 ||
		ownerAfterExpiry.UsedQuantity != 5 || ownerAfterExpiry.OverQuota != 2 {
		t.Fatalf("owner quota after expiry = %#v", ownerAfterExpiry)
	}
	_, err = svc.Claim(ctx, testAgentA, "plan-partial-after", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
}

func TestOwnerPlanStacksWithGrantsAndGrantsUsedFirst(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testPlanOwnerInternal)
	seedActiveOwnerPlan(store, testPlanOwnerInternal, 2, testNow.Add(-time.Hour), testNow.Add(24*time.Hour), "plan_stack")
	seedActiveGrant(store, testPlanOwnerInternal, 2, "grant_stack", testNow.Add(-time.Hour), testNow.Add(24*time.Hour))

	free, err := svc.Claim(ctx, testAgentA, "stack-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.OwnerPlanAllocated != 2 ||
		free.Quota.PurchasedQuantity != 4 || free.Quota.ServiceCapacity != 7 {
		t.Fatalf("stack free claim = %#v quota=%#v err=%v", free.Mailbox, free.Quota, err)
	}
	for i := 0; i < 6; i++ {
		res, err := svc.Claim(ctx, testAgentA, "stack-paid-"+string(rune('a'+i)), "agtim.io")
		if err != nil || res.Mailbox.Status != MailboxStatusActive || res.Quota.UsedQuantity != i+2 {
			t.Fatalf("grant/plan-backed claim %d = %#v err=%v", i, res.Mailbox, err)
		}
	}
	_, err = svc.Claim(ctx, testAgentA, "stack-denied", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	grantResult, err := svc.CreateGrant(ctx, GrantRequest{
		OwnerAccountID: testPlanOwnerInternal,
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
	if grantResult.Quota.OwnerPlanQuantity != 2 || grantResult.Quota.OwnerPlanAllocated != 2 ||
		grantResult.Quota.PurchasedQuantity != 5 || grantResult.Quota.ServiceCapacity != 8 ||
		grantResult.Quota.UsedQuantity != 7 || grantResult.Quota.OverQuota != 0 ||
		grantResult.Quota.AvailableQuantity != 1 {
		t.Fatalf("GrantResult quota = %#v", grantResult.Quota)
	}
}

func TestOwnerMailboxesArePooledAcrossFormerAgents(t *testing.T) {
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
	seedActiveOwnerPlan(store, testPlanOwnerInternal, 2, testNow.Add(-time.Hour), testNow.Add(time.Hour), "plan_global")
	seedActiveGrant(store, testPlanOwnerInternal, 1, "grant_global", testNow.Add(-time.Hour), testNow.Add(24*time.Hour))

	ids := make([]uuid.UUID, 0, 7)
	for i := 0; i < 7; i++ {
		mailbox := addOwnedMailbox(store, "", testPlanOwnerInternal, "global-"+string(rune('a'+i)), "agtim.io", i == 0, false, testNow.Add(time.Duration(i-10)*time.Hour))
		ids = append(ids, mailbox.ID)
	}
	list, err := svc.ListMailboxes(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("ListMailboxes: %v", err)
	}
	if len(list.Mailboxes) != 7 {
		t.Fatalf("pooled mailboxes = %d, want 7", len(list.Mailboxes))
	}
	if list.Quota.BaseQuantity != 3 || list.Quota.PurchasedQuantity != 3 ||
		list.Quota.ServiceCapacity != 6 || list.Quota.UsedQuantity != 7 ||
		list.Quota.OverQuota != 1 || list.Quota.OwnerPlanQuantity != 2 {
		t.Fatalf("pooled quota = %#v", list.Quota)
	}
	// Newest mailbox (id index 6) overflows; oldest six are active.
	if statusOf(list.Mailboxes, ids[6]) != MailboxStatusReadOnly {
		t.Fatalf("newest mailbox should be read_only")
	}
	for i := 0; i < 6; i++ {
		if statusOf(list.Mailboxes, ids[i]) != MailboxStatusActive {
			t.Fatalf("mailbox %d should be active", i)
		}
	}
	current = testNow.Add(2 * time.Hour)
	store.now = current
	expired, err := svc.ListMailboxes(ctx, testPlanOwnerPublic)
	if err != nil {
		t.Fatalf("ListMailboxes after expiry: %v", err)
	}
	if expired.Quota.ServiceCapacity != 4 || expired.Quota.OverQuota != 3 ||
		expired.Quota.OwnerPlanQuantity != 0 {
		t.Fatalf("quota after expiry = %#v", expired.Quota)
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

	retry, err := svc.UpsertOwnerPlan(ctx, request)
	if err != nil || retry.Entitlement != result.Entitlement {
		t.Fatalf("idempotent retry = %#v err=%v, want %#v", retry, err, result)
	}
	if len(store.ownerPlans) != 1 {
		t.Fatalf("idempotent retry added a second plan")
	}

	conflictingSeats := activePlanRequest(testPlanOwnerPublic, 27, "plan_key_1")
	_, err = svc.UpsertOwnerPlan(ctx, conflictingSeats)
	requireServiceError(t, err, CodeAlreadyExists, "idempotency_key")
	otherOwnerSameKey := activePlanRequest(otherPublic, 12, "plan_key_1")
	_, err = svc.UpsertOwnerPlan(ctx, otherOwnerSameKey)
	requireServiceError(t, err, CodeAlreadyExists, "idempotency_key")
	if store.ownerPlans[testPlanOwnerInternal].MailboxSeats != 12 || len(store.ownerPlans) != 1 {
		t.Fatalf("conflict mutated stored plans = %#v", store.ownerPlans)
	}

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
	_, err = svc.UpsertOwnerPlan(ctx, activePlanRequest("hum_test_unknown_owner", 12, "plan_unknown"))
	requireServiceError(t, err, CodeNotFound, "")
	if _, err := svc.UpsertOwnerPlan(ctx, activePlanRequest(testPlanOwnerPublic, OwnerPlanMaxSeats, "plan_key_max")); err != nil {
		t.Fatalf("max seats upsert: %v", err)
	}
	if store.ownerPlans[testPlanOwnerInternal].MailboxSeats != OwnerPlanMaxSeats {
		t.Fatalf("max seats stored = %d", store.ownerPlans[testPlanOwnerInternal].MailboxSeats)
	}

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
	store.seedQuotaSubject(noPlanInternal, 1)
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
