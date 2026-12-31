package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

const testOwner = "hum_test_owner_free_pool"

func addOwnedMailbox(store *fakeStore, agentID, ownerID, prefix, domain string, primary, free bool, at time.Time) Mailbox {
	store.seedOwner(agentID, ownerID)
	mailbox := Mailbox{
		ID:        uuid.New(),
		AgentID:   agentID,
		Address:   prefix + "@" + domain,
		Prefix:    prefix,
		Domain:    domain,
		IsPrimary: primary,
		IsFree:    free,
		CreatedAt: at,
	}
	store.mailboxes = append(store.mailboxes, mailbox)
	return mailbox
}

func TestOwnedAgentGetsOneFreeMailboxAndPaidCapacityForExtras(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	store.seedOwner(testAgentA, testOwner)
	ctx := context.Background()

	first, err := svc.Claim(ctx, testAgentA, "owned-one", "agtsi.xyz")
	if err != nil {
		t.Fatalf("first owned free claim: %v", err)
	}
	if !first.Mailbox.IsFree || !first.Mailbox.IsPrimary || first.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("first owned mailbox = %#v", first.Mailbox)
	}
	if first.Quota.BaseQuantity != 1 || first.Quota.UsedQuantity != 1 || first.Quota.AvailableQuantity != 0 ||
		first.Quota.ServiceCapacity != 1 || store.subjects[testAgentA].BaseQuantity != 1 {
		t.Fatalf("new owned Agent quota = %#v, subject=%#v", first.Quota, store.subjects[testAgentA])
	}

	// A second free mailbox for the same owned Agent is rejected even on an
	// unused free suffix and even though the owner still has pool slots left.
	_, err = svc.Claim(ctx, testAgentA, "owned-two", "agenticim.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")

	// An unused paid grant allows the extra mailbox; it is recorded as paid.
	store.seedGrant(QuotaGrant{
		AgentID: testAgentA, Quantity: 1, Source: "mailpay", OrderID: "mord_owned_1",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_owned_1",
	})
	second, err := svc.Claim(ctx, testAgentA, "owned-two", "agenticim.xyz")
	if err != nil {
		t.Fatalf("paid second mailbox: %v", err)
	}
	if second.Mailbox.IsFree || second.Mailbox.Status != MailboxStatusActive ||
		second.Quota.PurchasedQuantity != 1 || second.Quota.UsedQuantity != 2 || second.Quota.AvailableQuantity != 0 {
		t.Fatalf("paid second mailbox = %#v quota=%#v", second.Mailbox, second.Quota)
	}

	// Without another grant, agtim.io and further extras require capacity.
	_, err = svc.Claim(ctx, testAgentA, "owned-three", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	// Idempotent re-claim keeps the original free flag and status.
	again, err := svc.Claim(ctx, testAgentA, "owned-one", "agtsi.xyz")
	if err != nil || again.Mailbox.ID != first.Mailbox.ID || !again.Mailbox.IsFree ||
		again.Quota.UsedQuantity != 2 {
		t.Fatalf("idempotent owned claim = %#v, %v", again, err)
	}
}

func TestOwnerFreePoolAcrossOwnedAgents(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	agentA, agentB, agentC, agentD := testAgentA, testAgentB, "agt_test_agent_c", "agt_test_agent_d"
	store.seedOwner(agentA, testOwner)
	store.seedOwner(agentB, testOwner)
	store.seedOwner(agentC, testOwner)
	store.seedOwner(agentD, testOwner)

	claimA, err := svc.Claim(ctx, agentA, "owner-a", "agtsi.xyz")
	if err != nil || !claimA.Mailbox.IsFree || claimA.Quota.BaseQuantity != 1 {
		t.Fatalf("agent A free claim = %#v, %v", claimA, err)
	}
	claimB, err := svc.Claim(ctx, agentB, "owner-b", "agenticim.xyz")
	if err != nil || !claimB.Mailbox.IsFree {
		t.Fatalf("agent B free claim = %#v, %v", claimB, err)
	}
	claimC, err := svc.Claim(ctx, agentC, "owner-c", "agtrsi.xyz")
	if err != nil || !claimC.Mailbox.IsFree {
		t.Fatalf("agent C free claim = %#v, %v", claimC, err)
	}

	// Duplicate suffix across owned Agents requires purchased capacity.
	_, err = svc.Claim(ctx, agentD, "owner-d", "agtsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	// The 3 free mailboxes are now used across the owner's Agents, so a new
	// free suffix on a fresh owner Agent (if one existed) is rejected too.
	ownerFreeBefore := freeMailboxCount(func() []Mailbox {
		var all []Mailbox
		for _, m := range store.mailboxes {
			if store.owners[m.AgentID] == testOwner {
				all = append(all, m)
			}
		}
		return all
	}())
	if ownerFreeBefore != ownerFreePoolLimit {
		t.Fatalf("owner free mailboxes = %d, want %d", ownerFreeBefore, ownerFreePoolLimit)
	}

	// Paid capacity on one Agent allows a duplicate suffix there; this paid
	// mailbox is not a free mailbox and does not consume the owner's pool.
	store.seedGrant(QuotaGrant{
		AgentID: agentD, Quantity: 2, Source: "mailpay", OrderID: "mord_owner_d",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_owner_d",
	})
	paidD, err := svc.Claim(ctx, agentD, "owner-d", "agtsi.xyz")
	if err != nil || paidD.Mailbox.IsFree || paidD.Quota.BaseQuantity != 1 {
		t.Fatalf("agent D paid duplicate = %#v, %v", paidD, err)
	}
	// Agent D still has its own free mailbox available on an unused suffix?
	// All free suffixes are already used by the owner's other Agents, so a free
	// claim is denied by suffix ownership; another paid grant slot covers it.
	paidD2, err := svc.Claim(ctx, agentD, "owner-d2", "agenticim.xyz")
	if err != nil || paidD2.Mailbox.IsFree {
		t.Fatalf("agent D paid second = %#v, %v", paidD2, err)
	}
	if _, err := svc.Claim(ctx, agentD, "owner-d3", "agtim.io"); err == nil {
		// paid grant 2 is now fully used (two paid mailboxes), so agtim.io fails
		t.Fatalf("agent D exhausted paid grant: expected error, got nil")
	}
}

func TestPaidMailboxOnFreeSuffixDoesNotConsumeAgentFreeSlot(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	agentA, agentB := testAgentA, testAgentB
	store.seedOwner(agentA, testOwner)
	store.seedOwner(agentB, testOwner)

	// A owns the free agtsi.xyz slot.
	if _, err := svc.Claim(ctx, agentA, "owner-a", "agtsi.xyz"); err != nil {
		t.Fatalf("agent A free claim: %v", err)
	}
	// B buys capacity and claims agtsi.xyz as a paid mailbox (the owner free
	// suffix is already used by A).
	store.seedGrant(QuotaGrant{
		AgentID: agentB, Quantity: 1, Source: "mailpay", OrderID: "mord_b1",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_b1",
	})
	paidB, err := svc.Claim(ctx, agentB, "owner-b-paid", "agtsi.xyz")
	if err != nil || paidB.Mailbox.IsFree {
		t.Fatalf("agent B paid agtsi claim = %#v, %v", paidB, err)
	}
	// B still has its one free mailbox available on an unused owner suffix.
	freeB, err := svc.Claim(ctx, agentB, "owner-b-free", "agenticim.xyz")
	if err != nil || !freeB.Mailbox.IsFree || freeB.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("agent B free agenticim claim = %#v, %v", freeB, err)
	}
	if freeB.Quota.UsedQuantity != 2 || freeB.Quota.PurchasedQuantity != 1 || freeB.Quota.BaseQuantity != 1 {
		t.Fatalf("agent B quota = %#v", freeB.Quota)
	}
}

func TestOwnedGrandfatheredMailboxesKeepStatusAndUnusedEligibilityIsNotReused(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)
	store.seedQuotaSubject(testAgentA, 3)

	// Old #727 allocation: an owned Agent with two free mailboxes on different
	// suffixes plus a paid agtim.io mailbox (base 3, no grants).
	addOwnedMailbox(store, testAgentA, testOwner, "old-one", "agtsi.xyz", true, true, testNow.Add(-3*time.Hour))
	addOwnedMailbox(store, testAgentA, testOwner, "old-two", "agenticim.xyz", false, true, testNow.Add(-2*time.Hour))
	addOwnedMailbox(store, testAgentA, testOwner, "old-paid", "agtim.io", false, false, testNow.Add(-time.Hour))

	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes: %v", err)
	}
	if list.Quota.BaseQuantity != 3 || list.Quota.UsedQuantity != 3 || list.Quota.ServiceCapacity != 3 {
		t.Fatalf("grandfathered quota = %#v", list.Quota)
	}
	for _, mailbox := range list.Mailboxes {
		if mailbox.Status != MailboxStatusActive {
			t.Fatalf("grandfathered mailbox %s status = %q, want active", mailbox.Address, mailbox.Status)
		}
	}

	// The remaining unused free suffix (agtrsi.xyz) is NOT claimable free: the
	// Agent already has free mailboxes and the old base_quantity does not grant
	// new free eligibility under option A.
	_, err = svc.Claim(ctx, testAgentA, "new-three", "agtrsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")

	// Purchased capacity still works and keeps the old mailboxes active.
	store.seedGrant(QuotaGrant{
		AgentID: testAgentA, Quantity: 1, Source: "mailpay", OrderID: "mord_old",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_old",
	})
	paid, err := svc.Claim(ctx, testAgentA, "new-three", "agtrsi.xyz")
	if err != nil || paid.Mailbox.IsFree || paid.Mailbox.Status != MailboxStatusActive || paid.Quota.ServiceCapacity != 4 {
		t.Fatalf("grandfathered paid claim = %#v, %v", paid, err)
	}
	after, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(after.Mailboxes) != 4 {
		t.Fatalf("ListMailboxes after paid = %#v, %v", after, err)
	}
	for _, mailbox := range after.Mailboxes {
		if mailbox.Status != MailboxStatusActive {
			t.Fatalf("mailbox %s status after paid claim = %q, want active", mailbox.Address, mailbox.Status)
		}
	}
}

func TestOwnerFreePoolExhaustedWithGrandfatheredDuplicates(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	agentA, agentB, agentC := testAgentA, testAgentB, "agt_test_agent_c"
	store.seedOwner(agentA, testOwner)
	store.seedOwner(agentB, testOwner)
	store.seedOwner(agentC, testOwner)
	store.seedQuotaSubject(agentA, 3)
	store.seedQuotaSubject(agentB, 3)
	// Grandfathered: two Agents each have a free agtsi.xyz mailbox, plus one
	// free agenticim.xyz; total owner free = 3, agtrsi.xyz still unused.
	addOwnedMailbox(store, agentA, testOwner, "dup-a", "agtsi.xyz", true, true, testNow.Add(-4*time.Hour))
	addOwnedMailbox(store, agentA, testOwner, "free-ai", "agenticim.xyz", false, true, testNow.Add(-3*time.Hour))
	addOwnedMailbox(store, agentB, testOwner, "dup-b", "agtsi.xyz", true, true, testNow.Add(-2*time.Hour))

	_, err := svc.Claim(ctx, agentC, "free-trsi", "agtrsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")
}

func TestOwnerlessAgentKeepsLegacyThreeFreeSuffixRule(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()

	first, err := svc.Claim(ctx, testAgentA, "legacy-a", "agtsi.xyz")
	if err != nil || !first.Mailbox.IsFree || first.Quota.BaseQuantity != 3 {
		t.Fatalf("legacy first claim = %#v, %v", first, err)
	}
	if _, err := svc.Claim(ctx, testAgentA, "legacy-b", "agenticim.xyz"); err != nil {
		t.Fatalf("legacy second free suffix: %v", err)
	}
	if _, err := svc.Claim(ctx, testAgentA, "legacy-c", "agtrsi.xyz"); err != nil {
		t.Fatalf("legacy third free suffix: %v", err)
	}
	_, err = svc.Claim(ctx, testAgentA, "legacy-duplicate", "agtsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	_, err = svc.Claim(ctx, testAgentA, "legacy-paid", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
}

func TestOwnedAgentGrantFirstFreezesBaseOne(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)
	result, err := svc.CreateGrant(ctx, validGrantRequestFor(testAgentA))
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if result.Quota.BaseQuantity != 1 || store.subjects[testAgentA].BaseQuantity != 1 {
		t.Fatalf("grant-first owned quota = %#v subject=%#v", result.Quota, store.subjects[testAgentA])
	}
	free, err := svc.Claim(ctx, testAgentA, "grant-first-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.BaseQuantity != 1 {
		t.Fatalf("free claim after grant first = %#v, %v", free, err)
	}
	paid, err := svc.Claim(ctx, testAgentA, "grant-first-paid", "agtim.io")
	if err != nil || paid.Mailbox.IsFree || paid.Quota.PurchasedQuantity != 5 {
		t.Fatalf("paid claim after grant first = %#v, %v", paid, err)
	}
}
