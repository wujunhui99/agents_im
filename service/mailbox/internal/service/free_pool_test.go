package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

const testOwner = "hum_test_owner_free_pool"

func addOwnedMailbox(store *fakeStore, agentID, ownerID, prefix, domain string, primary, free bool, at time.Time) Mailbox {
	if agentID != "" {
		store.seedOwner(agentID, ownerID)
	}
	mailbox := Mailbox{
		ID:             uuid.New(),
		OwnerAccountID: ownerID,
		Address:        prefix + "@" + domain,
		Prefix:         prefix,
		Domain:         domain,
		IsPrimary:      primary,
		IsFree:         free,
		CreatedAt:      at,
	}
	store.mailboxes = append(store.mailboxes, mailbox)
	return mailbox
}

func TestHumanOwnerFreePoolAcrossSuffixes(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)

	first, err := svc.Claim(ctx, testAgentA, "owned-one", "agtsi.xyz")
	if err != nil {
		t.Fatalf("first human free claim: %v", err)
	}
	if !first.Mailbox.IsFree || !first.Mailbox.IsPrimary || first.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("first human mailbox = %#v", first.Mailbox)
	}
	if first.Mailbox.OwnerAccountID != testOwner {
		t.Fatalf("mailbox owner = %q, want %q", first.Mailbox.OwnerAccountID, testOwner)
	}
	if first.Quota.BaseQuantity != 3 || first.Quota.UsedQuantity != 1 || first.Quota.AvailableQuantity != 2 ||
		first.Quota.ServiceCapacity != 3 || store.subjects[testOwner].BaseQuantity != 3 {
		t.Fatalf("human owner quota = %#v, subject=%#v", first.Quota, store.subjects[testOwner])
	}

	second, err := svc.Claim(ctx, testAgentA, "owned-two", "agenticim.xyz")
	if err != nil || !second.Mailbox.IsFree {
		t.Fatalf("second human free suffix = %#v, %v", second.Mailbox, err)
	}
	third, err := svc.Claim(ctx, testOwner, "owned-three", "agtrsi.xyz")
	if err != nil || !third.Mailbox.IsFree || third.Quota.UsedQuantity != 3 {
		t.Fatalf("third human free suffix = %#v, %v", third, err)
	}

	// A duplicate free-eligible suffix and the paid-only domain both need
	// purchased capacity; capacity is now full (3/3).
	_, err = svc.Claim(ctx, testAgentA, "owned-dup", "agtsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	_, err = svc.Claim(ctx, testAgentA, "owned-paid", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	store.seedGrant(QuotaGrant{
		OwnerAccountID: testOwner, Quantity: 2, Source: "mailpay", OrderID: "mord_owned_1",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_owned_1",
	})
	paid, err := svc.Claim(ctx, testAgentA, "owned-paid", "agtim.io")
	if err != nil || paid.Mailbox.IsFree || paid.Quota.PurchasedQuantity != 2 ||
		paid.Quota.UsedQuantity != 4 || paid.Quota.AvailableQuantity != 1 {
		t.Fatalf("paid human mailbox = %#v quota=%#v err=%v", paid.Mailbox, paid.Quota, err)
	}
	again, err := svc.Claim(ctx, testAgentA, "owned-one", "agtsi.xyz")
	if err != nil || again.Mailbox.ID != first.Mailbox.ID || !again.Mailbox.IsFree ||
		again.Quota.UsedQuantity != 4 {
		t.Fatalf("idempotent claim = %#v err=%v", again, err)
	}
}

func TestPaidMailboxOnFreeSuffixDoesNotConsumeFreeSlot(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)
	store.seedOwner(testAgentB, testOwner)
	// A pre-existing paid mailbox on a free-eligible suffix does not consume
	// that suffix's free slot.
	addOwnedMailbox(store, "", testOwner, "owner-b-paid", "agtsi.xyz", true, false, testNow.Add(-time.Hour))
	freeB, err := svc.Claim(ctx, testAgentB, "owner-b-free", "agtsi.xyz")
	if err != nil || !freeB.Mailbox.IsFree {
		t.Fatalf("free agtsi claim after paid = %#v, %v", freeB, err)
	}
	if freeB.Quota.UsedQuantity != 2 || freeB.Quota.BaseQuantity != 3 || freeB.Quota.PurchasedQuantity != 0 {
		t.Fatalf("quota = %#v", freeB.Quota)
	}
}

func TestHumanOwnerGrandfatheredBasePreserved(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedQuotaSubject(testOwner, 3)
	addOwnedMailbox(store, "", testOwner, "old-one", "agtsi.xyz", true, true, testNow.Add(-3*time.Hour))
	addOwnedMailbox(store, "", testOwner, "old-two", "agenticim.xyz", false, true, testNow.Add(-2*time.Hour))
	addOwnedMailbox(store, "", testOwner, "old-paid", "agtim.io", false, false, testNow.Add(-time.Hour))

	list, err := svc.ListMailboxes(ctx, testOwner)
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
	// Base capacity is full; a new free suffix needs purchased capacity.
	_, err = svc.Claim(ctx, testOwner, "new-three", "agtrsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testOwner, Quantity: 1, Source: "mailpay", OrderID: "mord_old",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_old",
	})
	free, err := svc.Claim(ctx, testOwner, "new-three", "agtrsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Mailbox.Status != MailboxStatusActive ||
		free.Quota.ServiceCapacity != 4 {
		t.Fatalf("grandfathered grant-backed free claim = %#v, %v", free, err)
	}
	_, err = svc.Claim(ctx, testOwner, "new-paid", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testOwner, Quantity: 1, Source: "mailpay", OrderID: "mord_old2",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_old2",
	})
	paid, err := svc.Claim(ctx, testOwner, "new-paid", "agtim.io")
	if err != nil || paid.Mailbox.IsFree || paid.Mailbox.Status != MailboxStatusActive ||
		paid.Quota.ServiceCapacity != 5 {
		t.Fatalf("grandfathered paid claim = %#v, %v", paid, err)
	}
}

func TestHumanOwnerFreePoolExhausted(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	addOwnedMailbox(store, "", testOwner, "dup-a", "agtsi.xyz", true, true, testNow.Add(-4*time.Hour))
	addOwnedMailbox(store, "", testOwner, "free-ai", "agenticim.xyz", false, true, testNow.Add(-3*time.Hour))
	addOwnedMailbox(store, "", testOwner, "free-trsi", "agtrsi.xyz", false, true, testNow.Add(-2*time.Hour))
	// 3 free mailboxes are used and capacity is 3/3; duplicate suffix denied.
	_, err := svc.Claim(ctx, testOwner, "free-dup", "agenticim.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	// Purchase capacity: a new mailbox is paid, not a fourth free one.
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testOwner, Quantity: 1, Source: "mailpay", OrderID: "mord_exhaust",
		OrderLineID: "line_1", StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour),
		IdempotencyKey: "key_exhaust",
	})
	paid, err := svc.Claim(ctx, testOwner, "free-dup", "agenticim.xyz")
	if err != nil || paid.Mailbox.IsFree {
		t.Fatalf("paid claim after free pool exhausted = %#v, %v", paid, err)
	}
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

func TestHumanOwnerGrantFirstKeepsBaseThree(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()
	store.seedOwner(testAgentA, testOwner)
	result, err := svc.CreateGrant(ctx, validGrantRequestFor(testAgentA))
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if result.Quota.BaseQuantity != 3 || result.Quota.PurchasedQuantity != 5 ||
		store.subjects[testOwner].BaseQuantity != 3 {
		t.Fatalf("grant-first human quota = %#v subject=%#v", result.Quota, store.subjects[testOwner])
	}
	free, err := svc.Claim(ctx, testAgentA, "grant-first-free", "agtsi.xyz")
	if err != nil || !free.Mailbox.IsFree || free.Quota.BaseQuantity != 3 {
		t.Fatalf("free claim after grant first = %#v, %v", free, err)
	}
	paid, err := svc.Claim(ctx, testAgentA, "grant-first-paid", "agtim.io")
	if err != nil || paid.Mailbox.IsFree || paid.Quota.PurchasedQuantity != 5 {
		t.Fatalf("paid claim after grant first = %#v, %v", paid, err)
	}
}
