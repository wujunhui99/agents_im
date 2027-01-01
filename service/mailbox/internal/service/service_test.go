package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	testAgentA = "agt_test_agent_a"
	testAgentB = "agt_test_agent_b"
)

var testNow = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

func newTestService(store Store) *Service {
	return New(store, Options{
		Domain:         "agenticim.xyz",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz", "agtim.xyz"},
		DefaultDomain:  "agenticim.xyz",
		Now:            func() time.Time { return testNow },
	})
}

// newPerSuffixTestService mirrors the production domain configuration.
func newPerSuffixTestService(store Store) *Service {
	return New(store, Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return testNow },
	})
}

func validGrantRequestFor(agentID string) GrantRequest {
	return GrantRequest{
		OwnerAccountID: agentID,
		Quantity:       5,
		Source:         "mailpay",
		OrderID:        "mord_test_1",
		OrderLineID:    "line_1",
		BuyerAccountID: "hum_test_buyer",
		StartsAt:       testNow.Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt:      testNow.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		IdempotencyKey: "waffo:evt_test_1",
	}
}

func TestClaimNewAndIdempotent(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	result, err := svc.Claim(ctx, testAgentA, "  clink-test  ", "")
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	mailbox := result.Mailbox
	if mailbox.Address != "clink-test@agenticim.xyz" || mailbox.Prefix != "clink-test" || mailbox.Domain != "agenticim.xyz" {
		t.Fatalf("unexpected mailbox: %#v", mailbox)
	}
	if !mailbox.IsPrimary || mailbox.Status != MailboxStatusActive {
		t.Fatalf("new mailbox primary/status = %v/%q", mailbox.IsPrimary, mailbox.Status)
	}
	if !mailbox.CreatedAt.Equal(testNow) {
		t.Fatalf("CreatedAt = %v, want %v", mailbox.CreatedAt, testNow)
	}
	if mailbox.ID == uuid.Nil {
		t.Fatal("Claim did not return a mailbox id")
	}
	quota := result.Quota
	if quota.BaseQuantity != 3 || quota.PurchasedQuantity != 0 || quota.UsedQuantity != 1 ||
		quota.AvailableQuantity != 2 || quota.ClaimCapacity != 3 || quota.ServiceCapacity != 3 || quota.OverQuota != 0 || len(quota.Grants) != 0 {
		t.Fatalf("quota after first claim = %#v", quota)
	}
	if len(store.subjects) != 1 || store.subjects[testAgentA].BaseQuantity != 3 {
		t.Fatalf("quota subject = %#v, want base 3", store.subjects)
	}

	again, err := svc.Claim(ctx, testAgentA, "clink-test", "agenticim.xyz")
	if err != nil {
		t.Fatalf("idempotent Claim: %v", err)
	}
	if again.Mailbox.ID != mailbox.ID || again.Mailbox.Address != mailbox.Address ||
		!again.Mailbox.CreatedAt.Equal(mailbox.CreatedAt) || again.Quota.UsedQuantity != 1 {
		t.Fatalf("idempotent Claim returned %#v, want %#v", again, mailbox)
	}
	if store.countMailboxes(testAgentA) != 1 {
		t.Fatalf("mailbox count = %d, want 1", store.countMailboxes(testAgentA))
	}
}

func TestClaimMultipleMailboxesWithinFreeQuotaAndOverflow(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	first, err := svc.Claim(ctx, testAgentA, "clink-one", "agenticim.xyz")
	if err != nil {
		t.Fatalf("first Claim: %v", err)
	}
	second, err := svc.Claim(ctx, testAgentA, "clink-two", "agtsi.xyz")
	if err != nil {
		t.Fatalf("second Claim: %v", err)
	}
	thirdFree, err := svc.Claim(ctx, testAgentA, "clink-three", "agtrsi.xyz")
	if err != nil {
		t.Fatalf("third free Claim: %v", err)
	}
	if !first.Mailbox.IsPrimary || second.Mailbox.IsPrimary {
		t.Fatalf("primary flags = %v / %v", first.Mailbox.IsPrimary, second.Mailbox.IsPrimary)
	}
	if second.Mailbox.Status != MailboxStatusActive || thirdFree.Mailbox.Status != MailboxStatusActive ||
		thirdFree.Quota.UsedQuantity != 3 || thirdFree.Quota.AvailableQuantity != 0 ||
		thirdFree.Quota.ClaimCapacity != 3 {
		t.Fatalf("third free claim = %#v", thirdFree)
	}
	// All existing addresses remain idempotently claimable even at capacity.
	for _, existing := range []struct{ prefix, domain string }{
		{"clink-one", "agenticim.xyz"},
		{"clink-two", "agtsi.xyz"},
		{"clink-three", "agtrsi.xyz"},
	} {
		if again, err := svc.Claim(ctx, testAgentA, existing.prefix, existing.domain); err != nil || store.countMailboxes(testAgentA) != 3 {
			t.Fatalf("idempotent claim %s@%s = %#v, %v; count=%d", existing.prefix, existing.domain, again, err, store.countMailboxes(testAgentA))
		}
	}
	_, err = svc.Claim(ctx, testAgentA, "clink-four", "agenticim.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")

	// A paid grant adds claim capacity; the next claim uses it.
	grant := validGrantRequestFor(testAgentA)
	grant.Quantity = 1
	grant.OrderLineID = "line_quota"
	grant.IdempotencyKey = "key_quota"
	if _, err := svc.CreateGrant(ctx, grant); err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	fourth, err := svc.Claim(ctx, testAgentA, "clink-four", "agenticim.xyz")
	if err != nil {
		t.Fatalf("Claim after grant: %v", err)
	}
	if fourth.Quota.PurchasedQuantity != 1 || fourth.Quota.ServiceCapacity != 4 ||
		fourth.Quota.UsedQuantity != 4 || fourth.Quota.AvailableQuantity != 0 || fourth.Quota.OverQuota != 0 {
		t.Fatalf("quota after grant claim = %#v", fourth.Quota)
	}
	_, err = svc.Claim(ctx, testAgentA, "clink-five", "agtsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
}

func TestFreeQuotaIsOneMailboxPerFreeSuffix(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()

	// agtim.io is not free: a new claim there fails even with no mailboxes and
	// all free suffixes still unused.
	_, err := svc.Claim(ctx, testAgentA, "paid-only", "agtim.io")
	domainErr := requireServiceError(t, err, CodeQuotaExceeded, "domain")
	if !strings.Contains(domainErr.Message, "agtim.io") || !strings.Contains(domainErr.Message, "free") {
		t.Fatalf("agtim.io rejection message = %q", domainErr.Message)
	}
	if store.countMailboxes(testAgentA) != 0 {
		t.Fatal("rejected agtim.io claim created a mailbox")
	}

	// The first mailbox on each of the three free suffixes is free.
	freeSuffixes := []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"}
	var claimed []Mailbox
	for i, domain := range freeSuffixes {
		prefix := fmt.Sprintf("free-%d", i)
		result, err := svc.Claim(ctx, testAgentA, prefix, domain)
		if err != nil {
			t.Fatalf("first claim on %s: %v", domain, err)
		}
		if result.Mailbox.Address != prefix+"@"+domain || result.Mailbox.Status != MailboxStatusActive {
			t.Fatalf("claim on %s = %#v", domain, result.Mailbox)
		}
		claimed = append(claimed, result.Mailbox)
	}
	quota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil {
		t.Fatalf("GetQuota: %v", err)
	}
	if quota.BaseQuantity != 3 || quota.PurchasedQuantity != 0 || quota.UsedQuantity != 3 ||
		quota.AvailableQuantity != 0 || quota.ClaimCapacity != 3 || quota.ServiceCapacity != 3 || quota.OverQuota != 0 {
		t.Fatalf("quota after three free suffixes = %#v", quota)
	}
	if got := store.subjects[testAgentA].BaseQuantity; got != 3 {
		t.Fatalf("persisted base_quantity = %d, want 3", got)
	}

	// A second mailbox on an already-used free suffix requires purchased capacity.
	_, err = svc.Claim(ctx, testAgentA, "free-again", "agtsi.xyz")
	domainErr = requireServiceError(t, err, CodeQuotaExceeded, "domain")
	if !strings.Contains(domainErr.Message, "agtsi.xyz") || !strings.Contains(domainErr.Message, "already used") {
		t.Fatalf("duplicate free suffix message = %q", domainErr.Message)
	}
	// agtim.io still requires purchased capacity after the free slots are used.
	_, err = svc.Claim(ctx, testAgentA, "paid-too", "agtim.io")
	domainErr = requireServiceError(t, err, CodeQuotaExceeded, "domain")
	if !strings.Contains(domainErr.Message, "agtim.io") {
		t.Fatalf("agtim.io message = %q", domainErr.Message)
	}

	// Existing mailboxes stay idempotently claimable at capacity.
	again, err := svc.Claim(ctx, testAgentA, "free-0", "agtsi.xyz")
	if err != nil || again.Mailbox.ID != claimed[0].ID || again.Quota.UsedQuantity != 3 {
		t.Fatalf("idempotent claim at capacity = %#v, %v", again, err)
	}
}

func TestPurchasedCapacityCoversPaidAndDuplicateSuffixMailboxes(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newPerSuffixTestService(store)
	ctx := context.Background()

	grant := validGrantRequestFor(testAgentA)
	grant.Quantity = 2
	if _, err := svc.CreateGrant(ctx, grant); err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}

	paid, err := svc.Claim(ctx, testAgentA, "paid-primary", "agtim.io")
	if err != nil || !paid.Mailbox.IsPrimary || paid.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("paid agtim.io claim = %#v, %v", paid, err)
	}
	free1, err := svc.Claim(ctx, testAgentA, "free-agtsi", "agtsi.xyz")
	if err != nil {
		t.Fatalf("free agtsi claim: %v", err)
	}
	// The second agtsi mailbox consumes the second purchased slot.
	duplicate, err := svc.Claim(ctx, testAgentA, "dup-agtsi", "agtsi.xyz")
	if err != nil {
		t.Fatalf("purchased duplicate-suffix claim: %v", err)
	}
	// Unused free suffixes remain free even though purchased slots are used.
	free2, err := svc.Claim(ctx, testAgentA, "free-agenticim", "agenticim.xyz")
	if err != nil {
		t.Fatalf("unused free suffix agenticim: %v", err)
	}
	free3, err := svc.Claim(ctx, testAgentA, "free-agtrsi", "agtrsi.xyz")
	if err != nil {
		t.Fatalf("unused free suffix agtrsi: %v", err)
	}
	if free3.Quota.BaseQuantity != 3 || free3.Quota.PurchasedQuantity != 2 ||
		free3.Quota.UsedQuantity != 5 || free3.Quota.AvailableQuantity != 0 ||
		free3.Quota.ClaimCapacity != 5 || free3.Quota.ServiceCapacity != 5 || free3.Quota.OverQuota != 0 {
		t.Fatalf("quota after paid and free claims = %#v", free3.Quota)
	}
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(list.Mailboxes) != 5 {
		t.Fatalf("ListMailboxes = %#v, %v", list, err)
	}
	for _, mailbox := range list.Mailboxes {
		if mailbox.Status != MailboxStatusActive {
			t.Fatalf("mailbox %s status = %q, want active", mailbox.Address, mailbox.Status)
		}
	}
	for _, id := range []uuid.UUID{paid.Mailbox.ID, duplicate.Mailbox.ID, free1.Mailbox.ID, free2.Mailbox.ID, free3.Mailbox.ID} {
		found := false
		for _, mailbox := range list.Mailboxes {
			if mailbox.ID == id {
				found = true
			}
		}
		if !found {
			t.Fatalf("mailbox %v missing from list", id)
		}
	}

	// Exhausted purchased capacity rejects both more agtim.io and duplicates.
	_, err = svc.Claim(ctx, testAgentA, "paid-more", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	_, err = svc.Claim(ctx, testAgentA, "dup-again", "agtsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
}

func TestExistingMailboxesAreGrandfatheredByPerSuffixRules(t *testing.T) {
	store := newFakeStore(testNow)
	store.seedQuotaSubject(testAgentA, 3)
	legacyPrimary := store.addMailbox(testAgentA, "legacy-primary", "agtim.io", true, testNow.Add(-3*time.Hour))
	legacyDuplicate := store.addMailbox(testAgentA, "legacy-dup", "agtim.io", false, testNow.Add(-2*time.Hour))
	svc := newPerSuffixTestService(store)
	ctx := context.Background()

	// Pre-existing agtim.io mailboxes stay active and keep their addresses.
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(list.Mailboxes) != 2 {
		t.Fatalf("ListMailboxes = %#v, %v", list, err)
	}
	if list.Mailboxes[0].ID != legacyPrimary.ID || list.Mailboxes[1].ID != legacyDuplicate.ID {
		t.Fatalf("grandfathered order = %#v", list.Mailboxes)
	}
	for _, mailbox := range list.Mailboxes {
		if mailbox.Status != MailboxStatusActive {
			t.Fatalf("grandfathered mailbox %s status = %q, want active", mailbox.Address, mailbox.Status)
		}
	}
	if list.Quota.BaseQuantity != 3 || list.Quota.PurchasedQuantity != 0 || list.Quota.UsedQuantity != 2 ||
		list.Quota.AvailableQuantity != 1 || list.Quota.ServiceCapacity != 3 || list.Quota.OverQuota != 0 {
		t.Fatalf("grandfathered quota = %#v", list.Quota)
	}

	// Re-claiming a grandfathered paid-only address is still idempotent.
	again, err := svc.Claim(ctx, testAgentA, "legacy-primary", "agtim.io")
	if err != nil || again.Mailbox.ID != legacyPrimary.ID || again.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("idempotent legacy claim = %#v, %v", again, err)
	}

	// The remaining base slot can still be used on an unused free suffix.
	free, err := svc.Claim(ctx, testAgentA, "new-agtsi", "agtsi.xyz")
	if err != nil || free.Mailbox.Status != MailboxStatusActive || free.Quota.UsedQuantity != 3 || free.Quota.AvailableQuantity != 0 {
		t.Fatalf("free suffix claim for grandfathered Agent = %#v, %v", free, err)
	}
	// A new agtim.io mailbox still needs purchased capacity.
	_, err = svc.Claim(ctx, testAgentA, "another-legacy", "agtim.io")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	// A third free suffix has no base slot left and no purchased capacity.
	_, err = svc.Claim(ctx, testAgentA, "new-agenticim", "agenticim.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")
}

func TestOldBaseQuantityTwoIsReportedAndHonoredWithoutInvalidating(t *testing.T) {
	store := newFakeStore(testNow)
	store.seedQuotaSubject(testAgentA, 2)
	legacy := store.addMailbox(testAgentA, "legacy-one", "agenticim.xyz", true, testNow.Add(-time.Hour))
	svc := newPerSuffixTestService(store)
	ctx := context.Background()

	quota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil || quota.BaseQuantity != 2 || quota.PurchasedQuantity != 0 || quota.UsedQuantity != 1 ||
		quota.AvailableQuantity != 1 || quota.ClaimCapacity != 2 || quota.ServiceCapacity != 2 || quota.OverQuota != 0 {
		t.Fatalf("old base quota response = %#v, %v", quota, err)
	}
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(list.Mailboxes) != 1 || list.Mailboxes[0].ID != legacy.ID || list.Mailboxes[0].Status != MailboxStatusActive {
		t.Fatalf("old base mailboxes = %#v, %v", list, err)
	}
	// An un-migrated base 2 row still keeps its stored value and grants one
	// remaining free suffix before the base quota is exhausted.
	second, err := svc.Claim(ctx, testAgentA, "legacy-two", "agtsi.xyz")
	if err != nil || second.Quota.BaseQuantity != 2 || second.Quota.UsedQuantity != 2 || second.Quota.AvailableQuantity != 0 {
		t.Fatalf("second claim with old base = %#v, %v", second, err)
	}
	if store.subjects[testAgentA].BaseQuantity != 2 {
		t.Fatalf("stored base_quantity = %d, want 2", store.subjects[testAgentA].BaseQuantity)
	}
	_, err = svc.Claim(ctx, testAgentA, "legacy-three", "agtrsi.xyz")
	requireServiceError(t, err, CodeQuotaExceeded, "prefix")
}

func TestClaimRejectsAddressOwnedByAnotherAgent(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	if _, err := svc.Claim(ctx, testAgentA, "shared-prefix", ""); err != nil {
		t.Fatalf("Claim A: %v", err)
	}
	_, err := svc.Claim(ctx, testAgentB, "shared-prefix", "")
	domainErr := requireServiceError(t, err, CodeAlreadyExists, "prefix")
	if !strings.Contains(domainErr.Message, "already claimed") {
		t.Errorf("conflict message = %q", domainErr.Message)
	}
	if store.countMailboxes(testAgentB) != 0 {
		t.Fatal("conflicting Claim created a mailbox for the second agent")
	}
}

func TestClaimAddressConflictBeatsQuotaExceeded(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	if _, err := svc.Claim(ctx, testAgentA, "taken-prefix", ""); err != nil {
		t.Fatalf("Claim A: %v", err)
	}
	if _, err := svc.Claim(ctx, testAgentB, "b-one", ""); err != nil {
		t.Fatalf("Claim B1: %v", err)
	}
	if _, err := svc.Claim(ctx, testAgentB, "b-two", "agtsi.xyz"); err != nil {
		t.Fatalf("Claim B2: %v", err)
	}
	if _, err := svc.Claim(ctx, testAgentB, "b-three", "agtrsi.xyz"); err != nil {
		t.Fatalf("Claim B3: %v", err)
	}
	// B is at capacity, but the requested address belongs to A: the address
	// conflict takes precedence over QUOTA_EXCEEDED.
	_, err := svc.Claim(ctx, testAgentB, "taken-prefix", "")
	requireServiceError(t, err, CodeAlreadyExists, "prefix")
}

func TestClaimInvalidAgentPrefixAndDomain(t *testing.T) {
	store := newFakeStore(testNow)
	svc := New(store, Options{
		Domain:         "agenticim.xyz",
		AllowedDomains: []string{"agenticim.xyz", "agtsi.xyz"},
		DefaultDomain:  "agenticim.xyz",
		Now:            func() time.Time { return testNow },
	})
	ctx := context.Background()

	_, err := svc.Claim(ctx, "bad-agent", "clink-test", "")
	requireServiceError(t, err, CodeInvalidArgument, "owner_account_id")
	_, err = svc.Claim(ctx, testAgentA, "admin", "")
	requireServiceError(t, err, CodeInvalidArgument, "prefix")
	_, err = svc.Claim(ctx, testAgentA, "clink-test", "example.com")
	requireServiceError(t, err, CodeInvalidArgument, "domain")
	_, err = svc.Claim(ctx, testAgentA, "clink-test", "bad domain")
	requireServiceError(t, err, CodeInvalidArgument, "domain")
	if len(store.mailboxes) != 0 {
		t.Fatal("invalid claims must not create mailboxes")
	}

	// Default domain is used when omitted.
	defaulted, err := svc.Claim(ctx, testAgentA, "clink-default", "")
	if err != nil || defaulted.Mailbox.Domain != "agenticim.xyz" || defaulted.Mailbox.Address != "clink-default@agenticim.xyz" {
		t.Fatalf("default-domain claim = %#v, %v", defaulted, err)
	}
	// Any allowed domain can be requested; input is normalized.
	secondSuffix, err := svc.Claim(ctx, testAgentA, "clink-other", " AGTSI.XYZ. ")
	if err != nil || secondSuffix.Mailbox.Domain != "agtsi.xyz" || secondSuffix.Mailbox.Address != "clink-other@agtsi.xyz" {
		t.Fatalf("other free suffix claim = %#v, %v", secondSuffix, err)
	}
}

func TestClaimFallsBackToLegacyDefaultDomainWhenUnset(t *testing.T) {
	store := newFakeStore(testNow)
	svc := New(store, Options{Now: func() time.Time { return testNow }})
	ctx := context.Background()
	// The legacy default domain is not one of the three free suffixes, so a
	// new claim there requires purchased capacity.
	_, err := svc.Claim(ctx, testAgentA, "clink-test", "")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	if svc.Domain() != "agtim.xyz" {
		t.Fatalf("Domain() = %q", svc.Domain())
	}
	// With no allowed-list override only the legacy domain is claimable.
	_, err = svc.Claim(context.Background(), testAgentA, "clink-other", "agtim.io")
	requireServiceError(t, err, CodeInvalidArgument, "domain")
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentA, Quantity: 1, Source: "mailpay", OrderID: "mord_legacy", OrderLineID: "line_1",
		StartsAt: testNow.Add(-time.Hour), ExpiresAt: testNow.Add(time.Hour), IdempotencyKey: "key_legacy",
	})
	result, err := svc.Claim(ctx, testAgentA, "clink-test", "")
	if err != nil || result.Mailbox.Domain != "agtim.xyz" || result.Quota.PurchasedQuantity != 1 {
		t.Fatalf("paid legacy claim = %#v, %v", result, err)
	}
}

func TestDomainsReturnsConfiguredOrderAndDefault(t *testing.T) {
	store := newFakeStore(testNow)
	svc := New(store, Options{
		Domain:         "agtim.xyz",
		AllowedDomains: []string{" AGTIM.IO ", "agenticim.xyz", "agtim.io", "", "agtrsi.xyz.", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return testNow },
	})

	domains := svc.Domains()
	if len(domains.Domains) != 4 || domains.Domains[0] != "agtim.io" ||
		domains.Domains[1] != "agenticim.xyz" || domains.Domains[2] != "agtrsi.xyz" ||
		domains.Domains[3] != "agtsi.xyz" {
		t.Fatalf("Domains() = %#v", domains)
	}
	if domains.DefaultDomain != "agtim.io" {
		t.Fatalf("DefaultDomain = %q", domains.DefaultDomain)
	}
	// The response owns its slice: callers must not be able to mutate service state.
	domains.Domains[0] = "mutated.example"
	if got := svc.Domains().Domains[0]; got != "agtim.io" {
		t.Fatalf("Domains() leaked internal slice: %q", got)
	}
}

func TestClaimExistingAddressRemainsIdempotentAfterDomainDisabled(t *testing.T) {
	store := newFakeStore(testNow)
	store.seedMailbox(testAgentA, "legacy")
	svc := New(store, Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return testNow },
	})
	ctx := context.Background()

	// The existing agtim.xyz address still belongs to the Agent, so re-claiming
	// it is idempotent even though agtim.xyz is no longer allowed for new claims.
	reclaimed, err := svc.Claim(ctx, testAgentA, "legacy", "agtim.xyz")
	if err != nil {
		t.Fatalf("re-claim existing disabled-domain mailbox: %v", err)
	}
	if reclaimed.Mailbox.Address != "legacy@agtim.xyz" || reclaimed.Quota.UsedQuantity != 1 {
		t.Fatalf("re-claim result = %#v", reclaimed)
	}
	// A new address in the disabled domain is still rejected.
	_, err = svc.Claim(ctx, testAgentA, "legacy-two", "agtim.xyz")
	requireServiceError(t, err, CodeInvalidArgument, "domain")
	if store.countMailboxes(testAgentA) != 1 {
		t.Fatalf("mailbox count = %d, want 1", store.countMailboxes(testAgentA))
	}
}

func TestClaimInsertConflictReportsAlreadyExists(t *testing.T) {
	store := newFakeStore(testNow)
	store.insertMailboxFn = func(context.Context, Mailbox) (Mailbox, bool, error) {
		return Mailbox{}, false, nil
	}
	svc := newTestService(store)
	_, err := svc.Claim(context.Background(), testAgentA, "clink-test", "")
	requireServiceError(t, err, CodeAlreadyExists, "prefix")
	if len(store.mailboxes) != 0 {
		t.Fatal("conflicting claim must not create a mailbox")
	}
}

func TestQuotaSubjectIsCreatedLazilyAndFrozen(t *testing.T) {
	store := newFakeStore(testNow)
	svc := New(store, Options{Domain: "agenticim.xyz", FreeQuota: 5, Now: func() time.Time { return testNow }})
	ctx := context.Background()

	quota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil {
		t.Fatalf("GetQuota: %v", err)
	}
	if quota.BaseQuantity != 5 || quota.ServiceCapacity != 5 || quota.ClaimCapacity != 5 {
		t.Fatalf("quota before subject = %#v", quota)
	}
	if len(store.subjects) != 0 {
		t.Fatal("GET quota must not create a quota_subject row")
	}
	mailboxes, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil || len(mailboxes.Mailboxes) != 0 || mailboxes.Quota.BaseQuantity != 5 {
		t.Fatalf("ListMailboxes without mailbox = %#v, %v", mailboxes, err)
	}
	if len(store.subjects) != 0 {
		t.Fatal("GET mailboxes must not create a quota_subject row")
	}

	if _, err := svc.Claim(ctx, testAgentA, "clink-test", ""); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if got := store.subjects[testAgentA].BaseQuantity; got != 5 {
		t.Fatalf("persisted base_quantity = %d, want 5", got)
	}
	// A later process with a different MAILBOX_FREE_QUOTA must not change the
	// frozen value.
	later := New(store, Options{Domain: "agenticim.xyz", FreeQuota: 9, Now: func() time.Time { return testNow }})
	quota, err = later.GetQuota(ctx, testAgentA)
	if err != nil || quota.BaseQuantity != 5 {
		t.Fatalf("quota after config change = %#v, %v", quota, err)
	}
}

func TestGetMailboxNotFoundMessage(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)

	_, err := svc.GetMailbox(context.Background(), testAgentA)
	domainErr := requireServiceError(t, err, CodeNotFound, "")
	if domainErr.Message != "mailbox not claimed" {
		t.Fatalf("message = %q, want %q", domainErr.Message, "mailbox not claimed")
	}
}

func TestGetMailboxReturnsPrimary(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	primary := store.addMailbox(testAgentA, "clink-primary", "agtim.xyz", true, testNow.Add(-time.Hour))
	store.addMailbox(testAgentA, "clink-second", "agtim.xyz", false, testNow)
	store.seedQuotaSubject(testAgentA, 2)

	got, err := svc.GetMailbox(context.Background(), testAgentA)
	if err != nil {
		t.Fatalf("GetMailbox: %v", err)
	}
	if got.Mailbox.ID != primary.ID || !got.Mailbox.IsPrimary || got.Mailbox.Status != MailboxStatusActive {
		t.Fatalf("GetMailbox = %#v, want primary %#v", got.Mailbox, primary)
	}
	if got.Quota.UsedQuantity != 2 || got.Quota.AvailableQuantity != 0 {
		t.Fatalf("quota = %#v", got.Quota)
	}
}

func TestListMailboxesPrimaryFirstAndRetentionStatus(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	store.seedQuotaSubject(testAgentA, 1)
	// Primary is created after a secondary but must still sort first and keep
	// the retained slot.
	secondaryOld := store.addMailbox(testAgentA, "old-second", "agtim.xyz", false, testNow.Add(-3*time.Hour))
	primary := store.addMailbox(testAgentA, "new-primary", "agtim.xyz", true, testNow.Add(-2*time.Hour))
	secondaryNew := store.addMailbox(testAgentA, "new-second", "agtim.xyz", false, testNow.Add(-time.Hour))

	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes: %v", err)
	}
	wantIDs := []uuid.UUID{primary.ID, secondaryOld.ID, secondaryNew.ID}
	if len(list.Mailboxes) != 3 {
		t.Fatalf("mailbox count = %d", len(list.Mailboxes))
	}
	for i, wantID := range wantIDs {
		if list.Mailboxes[i].ID != wantID {
			t.Fatalf("mailbox[%d] = %v, want %v", i, list.Mailboxes[i].ID, wantID)
		}
	}
	if list.Mailboxes[0].Status != MailboxStatusActive ||
		list.Mailboxes[1].Status != MailboxStatusReadOnly ||
		list.Mailboxes[2].Status != MailboxStatusReadOnly {
		t.Fatalf("statuses = %q/%q/%q", list.Mailboxes[0].Status, list.Mailboxes[1].Status, list.Mailboxes[2].Status)
	}
	if list.Quota.UsedQuantity != 3 || list.Quota.ServiceCapacity != 1 ||
		list.Quota.AvailableQuantity != 0 || list.Quota.OverQuota != 2 || list.Quota.ClaimCapacity != 1 {
		t.Fatalf("quota = %#v", list.Quota)
	}

	// One active paid slot extends retention to the older secondary.
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentA,
		Quantity:       1,
		Source:         "mailpay",
		OrderID:        "mord_retention",
		OrderLineID:    "line_1",
		StartsAt:       testNow.Add(-time.Hour),
		ExpiresAt:      testNow.Add(time.Hour),
	})
	list, err = svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes after grant: %v", err)
	}
	if list.Mailboxes[0].Status != MailboxStatusActive ||
		list.Mailboxes[1].Status != MailboxStatusActive ||
		list.Mailboxes[2].Status != MailboxStatusReadOnly {
		t.Fatalf("statuses after grant = %q/%q/%q", list.Mailboxes[0].Status, list.Mailboxes[1].Status, list.Mailboxes[2].Status)
	}
	if list.Quota.PurchasedQuantity != 1 || list.Quota.ServiceCapacity != 2 || list.Quota.OverQuota != 1 {
		t.Fatalf("quota after grant = %#v", list.Quota)
	}
}

func TestGrantExpiryMakesMailboxesReadOnlyAndNewGrantRecovers(t *testing.T) {
	current := testNow
	store := newFakeStore(testNow)
	svc := New(store, Options{
		Domain:         "agenticim.xyz",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agenticim.xyz",
		Now:            func() time.Time { return current },
	})
	ctx := context.Background()

	store.now = testNow
	primary, err := svc.Claim(ctx, testAgentA, "alpha-one", "")
	if err != nil {
		t.Fatalf("Claim 1: %v", err)
	}
	store.now = testNow.Add(time.Second)
	second, err := svc.Claim(ctx, testAgentA, "alpha-two", "agtsi.xyz")
	if err != nil {
		t.Fatalf("Claim 2: %v", err)
	}
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentA,
		Quantity:       2,
		Source:         "mailpay",
		OrderID:        "mord_expiry",
		OrderLineID:    "line_1",
		StartsAt:       testNow.Add(-time.Hour),
		ExpiresAt:      testNow.Add(time.Hour),
		IdempotencyKey: "key_expiry",
	})
	store.now = testNow.Add(2 * time.Second)
	third, err := svc.Claim(ctx, testAgentA, "alpha-three", "agtrsi.xyz")
	if err != nil {
		t.Fatalf("Claim 3: %v", err)
	}
	store.now = testNow.Add(3 * time.Second)
	fourth, err := svc.Claim(ctx, testAgentA, "alpha-four", "")
	if err != nil {
		t.Fatalf("Claim 4: %v", err)
	}
	if third.Mailbox.Status != MailboxStatusActive || fourth.Mailbox.Status != MailboxStatusActive ||
		fourth.Quota.ServiceCapacity != 5 || fourth.Quota.PurchasedQuantity != 2 {
		t.Fatalf("third/fourth = %#v / %#v", third, fourth)
	}

	// Expire the grant: capacity drops to base 3, the newest mailbox goes
	// read-only, used stays 4 and over_quota becomes 1.
	current = testNow.Add(2 * time.Hour)
	store.now = current
	quota, err := svc.GetQuota(ctx, testAgentA)
	if err != nil {
		t.Fatalf("GetQuota expired: %v", err)
	}
	if quota.PurchasedQuantity != 0 || quota.ServiceCapacity != 3 || quota.ClaimCapacity != 3 ||
		quota.UsedQuantity != 4 || quota.AvailableQuantity != 0 || quota.OverQuota != 1 {
		t.Fatalf("quota after expiry = %#v", quota)
	}
	if len(quota.Grants) != 1 || quota.Grants[0].Status != GrantStatusExpired {
		t.Fatalf("grants after expiry = %#v", quota.Grants)
	}
	list, err := svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes expired: %v", err)
	}
	for i, mailbox := range list.Mailboxes {
		want := MailboxStatusReadOnly
		if i < 3 {
			want = MailboxStatusActive
		}
		if mailbox.Status != want {
			t.Fatalf("mailbox[%d] status = %q, want %q", i, mailbox.Status, want)
		}
	}
	// Expired capacity cannot be used for new claims.
	_, err = svc.Claim(ctx, testAgentA, "alpha-five", "")
	requireServiceError(t, err, CodeQuotaExceeded, "domain")
	// Re-claiming an existing (now read-only) address is still idempotent.
	reclaimed, err := svc.Claim(ctx, testAgentA, "alpha-four", "")
	if err != nil || reclaimed.Mailbox.ID != fourth.Mailbox.ID || reclaimed.Mailbox.Status != MailboxStatusReadOnly {
		t.Fatalf("idempotent claim of read-only mailbox = %#v, %v", reclaimed, err)
	}
	// A new grant restores capacity and the retained mailboxes become active.
	added, err := svc.CreateGrant(ctx, GrantRequest{
		OwnerAccountID: testAgentA,
		Quantity:       2,
		Source:         "mailpay",
		OrderID:        "mord_recover",
		OrderLineID:    "line_1",
		BuyerAccountID: "hum_buyer",
		StartsAt:       current.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt:      current.Add(24 * time.Hour).Format(time.RFC3339),
		IdempotencyKey: "key_recover",
	})
	if err != nil {
		t.Fatalf("CreateGrant recover: %v", err)
	}
	if added.Quota.PurchasedQuantity != 2 || added.Quota.ServiceCapacity != 5 || added.Quota.OverQuota != 0 ||
		added.Quota.AvailableQuantity != 1 || added.Quota.UsedQuantity != 4 {
		t.Fatalf("quota after recovery = %#v", added.Quota)
	}
	list, err = svc.ListMailboxes(ctx, testAgentA)
	if err != nil {
		t.Fatalf("ListMailboxes recovered: %v", err)
	}
	for i, mailbox := range list.Mailboxes {
		if mailbox.Status != MailboxStatusActive {
			t.Fatalf("mailbox[%d] status after recovery = %q", i, mailbox.Status)
		}
	}
	if list.Mailboxes[0].ID != primary.Mailbox.ID || list.Mailboxes[1].ID != second.Mailbox.ID {
		t.Fatalf("retention order changed: %#v", list.Mailboxes)
	}
	// Grants list reports the expired one alongside the active one.
	if len(added.Quota.Grants) != 2 || added.Quota.Grants[0].Status != GrantStatusExpired || added.Quota.Grants[1].Status != GrantStatusActive {
		t.Fatalf("grant statuses = %#v", added.Quota.Grants)
	}
}

func TestCreateGrantValidationIdempotencyAndConflicts(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	request := validGrantRequestFor(testAgentA)
	first, err := svc.CreateGrant(ctx, request)
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if first.Grant.GrantID == uuid.Nil || first.Grant.Quantity != 5 || first.Grant.Status != GrantStatusActive {
		t.Fatalf("grant = %#v", first.Grant)
	}
	if first.Quota.BaseQuantity != 3 || first.Quota.PurchasedQuantity != 5 || first.Quota.UsedQuantity != 0 ||
		first.Quota.AvailableQuantity != 8 || first.Quota.ClaimCapacity != 8 || first.Quota.ServiceCapacity != 8 {
		t.Fatalf("quota after grant = %#v", first.Quota)
	}
	if got := store.subjects[testAgentA].BaseQuantity; got != 3 {
		t.Fatalf("grant lazily created subject with base %d, want 3", got)
	}

	// Exact retry returns the same grant and does not stack capacity.
	retry, err := svc.CreateGrant(ctx, request)
	if err != nil {
		t.Fatalf("retry CreateGrant: %v", err)
	}
	if retry.Grant.GrantID != first.Grant.GrantID || retry.Quota.PurchasedQuantity != 5 || len(store.grants) != 1 {
		t.Fatalf("idempotent retry = %#v, grants=%d", retry, len(store.grants))
	}

	// Same idempotency key with a different payload is a conflict.
	changed := request
	changed.Quantity = 6
	_, err = svc.CreateGrant(ctx, changed)
	requireServiceError(t, err, CodeAlreadyExists, "idempotency_key")

	// Same order line under a new idempotency key is a conflict.
	newKey := request
	newKey.IdempotencyKey = "waffo:evt_test_2"
	_, err = svc.CreateGrant(ctx, newKey)
	requireServiceError(t, err, CodeAlreadyExists, "order_line_id")

	// A different order line and key adds capacity cumulatively.
	second := request
	second.OrderID = "mord_test_2"
	second.OrderLineID = "line_2"
	second.IdempotencyKey = "waffo:evt_test_3"
	second.Quantity = 3
	result, err := svc.CreateGrant(ctx, second)
	if err != nil {
		t.Fatalf("second CreateGrant: %v", err)
	}
	if result.Quota.PurchasedQuantity != 8 || result.Quota.ServiceCapacity != 11 || len(store.grants) != 2 {
		t.Fatalf("cumulative quota = %#v, grants=%d", result.Quota, len(store.grants))
	}
	// Expired/revoked grants are listed but do not count.
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentB, Quantity: 99, Source: "mailpay", OrderID: "mord_other", OrderLineID: "line_9",
		StartsAt: testNow.Add(-2 * time.Hour), ExpiresAt: testNow.Add(-time.Hour), IdempotencyKey: "key_other",
	})
	quotaB, err := svc.GetQuota(ctx, testAgentB)
	if err != nil || quotaB.PurchasedQuantity != 0 || quotaB.ServiceCapacity != 3 || len(quotaB.Grants) != 1 || quotaB.Grants[0].Status != GrantStatusExpired {
		t.Fatalf("quota B = %#v, %v", quotaB, err)
	}
}

func TestCreateGrantValidationRejectsBadInputWithoutSideEffects(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	base := validGrantRequestFor(testAgentB)

	cases := []struct {
		name   string
		mutate func(*GrantRequest)
		field  string
	}{
		{name: "bad owner", mutate: func(r *GrantRequest) { r.OwnerAccountID = "bad-owner" }, field: "owner_account_id"},
		{name: "zero quantity", mutate: func(r *GrantRequest) { r.Quantity = 0 }, field: "quantity"},
		{name: "negative quantity", mutate: func(r *GrantRequest) { r.Quantity = -2 }, field: "quantity"},
		{name: "empty source", mutate: func(r *GrantRequest) { r.Source = "  " }, field: "source"},
		{name: "empty order id", mutate: func(r *GrantRequest) { r.OrderID = "" }, field: "order_id"},
		{name: "empty order line", mutate: func(r *GrantRequest) { r.OrderLineID = " " }, field: "order_line_id"},
		{name: "empty idempotency key", mutate: func(r *GrantRequest) { r.IdempotencyKey = "" }, field: "idempotency_key"},
		{name: "bad buyer", mutate: func(r *GrantRequest) { r.BuyerAccountID = "agt_not_human" }, field: "buyer_account_id"},
		{name: "bad starts_at", mutate: func(r *GrantRequest) { r.StartsAt = "soon" }, field: "starts_at"},
		{name: "bad expires_at", mutate: func(r *GrantRequest) { r.ExpiresAt = "later" }, field: "expires_at"},
		{name: "equal period", mutate: func(r *GrantRequest) { r.ExpiresAt = r.StartsAt }, field: "expires_at"},
		{name: "reversed period", mutate: func(r *GrantRequest) { r.ExpiresAt = testNow.Add(-2 * time.Hour).Format(time.RFC3339) }, field: "expires_at"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := base
			tc.mutate(&request)
			_, err := svc.CreateGrant(ctx, request)
			requireServiceError(t, err, CodeInvalidArgument, tc.field)
		})
	}
	if len(store.grants) != 0 {
		t.Fatalf("invalid grant requests inserted %d grants", len(store.grants))
	}
	if _, exists := store.subjects[testAgentB]; exists {
		t.Fatal("invalid grant request created a quota subject")
	}

	// An omitted buyer_account_id is allowed and stored empty.
	request := base
	request.BuyerAccountID = ""
	if _, err := svc.CreateGrant(ctx, request); err != nil {
		t.Fatalf("grant without buyer: %v", err)
	}
}

func TestCreateGrantKeepsExistingBaseQuantity(t *testing.T) {
	store := newFakeStore(testNow)
	store.seedQuotaSubject(testAgentA, 7)
	svc := newTestService(store)
	result, err := svc.CreateGrant(context.Background(), validGrantRequestFor(testAgentA))
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if result.Quota.BaseQuantity != 7 || result.Quota.ServiceCapacity != 12 {
		t.Fatalf("quota = %#v", result.Quota)
	}
	if store.subjects[testAgentA].BaseQuantity != 7 {
		t.Fatal("grant overwrote existing base_quantity")
	}
}

func TestRevokedGrantDoesNotCountAndIsListed(t *testing.T) {
	store := newFakeStore(testNow)
	store.seedQuotaSubject(testAgentA, 2)
	revokedAt := testNow.Add(-time.Minute)
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentA, Quantity: 4, Source: "mailpay", OrderID: "mord_rev", OrderLineID: "line_1",
		StartsAt: testNow.Add(-2 * time.Hour), ExpiresAt: testNow.Add(2 * time.Hour),
		RevokedAt: &revokedAt, IdempotencyKey: "key_rev",
	})
	svc := newTestService(store)
	quota, err := svc.GetQuota(context.Background(), testAgentA)
	if err != nil {
		t.Fatalf("GetQuota: %v", err)
	}
	if quota.PurchasedQuantity != 0 || quota.ServiceCapacity != 2 || len(quota.Grants) != 1 ||
		quota.Grants[0].Status != GrantStatusRevoked {
		t.Fatalf("quota = %#v", quota)
	}
}

func TestListInboxValidatesOptions(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "clink-test")
	ctx := context.Background()

	for _, limit := range []string{"abc", "0", "51", "-1", "1.5", " 5", "5 "} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: limit})
		requireServiceError(t, err, CodeInvalidArgument, "limit")
	}
	for _, cursor := range []string{"not-a-cursor", encodeCursor(0), "bm90LWEtY3Vyc29y"} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Cursor: cursor})
		requireServiceError(t, err, CodeInvalidArgument, "cursor")
	}
	for _, unread := range []string{"1", "yes", "t", "true "} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{UnreadOnly: unread})
		requireServiceError(t, err, CodeInvalidArgument, "unread_only")
	}
	_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{MailboxID: "not-a-uuid"})
	requireServiceError(t, err, CodeInvalidArgument, "mailbox_id")
	if len(store.listCalls) != 0 {
		t.Fatalf("invalid queries reached the store %d time(s)", len(store.listCalls))
	}

	page, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", UnreadOnly: "TRUE"})
	if err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	if len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("unexpected empty page: %#v", page)
	}
	if len(store.listCalls) != 1 || store.listCalls[0].limit != 50 || !store.listCalls[0].unreadOnly {
		t.Fatalf("store call = %#v", store.listCalls)
	}
}

func TestListInboxRequiresMailbox(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)

	_, err := svc.ListInbox(context.Background(), testAgentA, InboxQuery{})
	domainErr := requireServiceError(t, err, CodeNotFound, "")
	if domainErr.Message != "mailbox not claimed" {
		t.Fatalf("message = %q", domainErr.Message)
	}
}

func TestListInboxCursorOrderingReadStateAndVisibility(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "clink-test")
	mailboxB := store.seedMailbox(testAgentB, "other-prefix")
	msgB := store.seedMessage(mailboxB.ID, Message{Subject: "foreign", To: []string{mailboxB.Address}, TextBody: "foreign body"})

	var ids []uuid.UUID
	for i := 1; i <= 5; i++ {
		message := Message{
			FromAddress: "sender@example.com",
			FromName:    "Sender",
			To:          []string{mailboxA.Address},
			Subject:     fmt.Sprintf("m%d", i),
			TextBody:    fmt.Sprintf("body-%d", i),
		}
		if i == 4 {
			message.Attachments = []Attachment{{Filename: "a.txt", ContentType: "text/plain", Size: 3}}
		}
		seeded := store.seedMessage(mailboxA.ID, message)
		ids = append(ids, seeded.ID)
	}

	page1, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if got := subjectList(page1.Messages); got != "m5,m4" {
		t.Fatalf("page 1 subjects = %s", got)
	}
	if page1.NextCursor == "" {
		t.Fatal("page 1 next_cursor is empty")
	}
	// msgB was seeded first (seq 1), so A's messages have seq 2..6. Page 1
	// returns m5 (seq 6) and m4 (seq 5); the cursor points at the last returned
	// row so the next page uses mail_seq < 5.
	if seq, err := decodeCursor(page1.NextCursor); err != nil || seq != 5 {
		t.Fatalf("page 1 cursor seq = %d, %v; want 5", seq, err)
	}
	if !page1.Messages[1].HasAttachments || page1.Messages[0].HasAttachments {
		t.Fatalf("has_attachments flags = %v, %v", page1.Messages[0].HasAttachments, page1.Messages[1].HasAttachments)
	}
	if page1.Messages[0].ReadAt != nil {
		t.Fatal("new message reported as read")
	}
	for _, item := range page1.Messages {
		if item.ID == msgB.ID || item.Subject == "foreign" {
			t.Fatal("inbox leaked another mailbox's message")
		}
	}

	page2, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if got := subjectList(page2.Messages); got != "m3,m2" {
		t.Fatalf("page 2 subjects = %s", got)
	}
	page3, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page2.NextCursor})
	if err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if got := subjectList(page3.Messages); got != "m1" {
		t.Fatalf("page 3 subjects = %s", got)
	}
	if page3.NextCursor != "" {
		t.Fatalf("last page next_cursor = %q, want empty", page3.NextCursor)
	}
	if len(store.listCalls) != 3 {
		t.Fatalf("list calls = %#v", store.listCalls)
	}
	if store.listCalls[0].mailboxID != mailboxA.ID || store.listCalls[1].beforeSeq != 5 || store.listCalls[2].beforeSeq != 3 {
		t.Fatalf("store list calls = %#v", store.listCalls)
	}

	// Reading m3 marks only A's copy. unread_only must then omit it while B's
	// copy remains untouched and invisible to A.
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(ids[2]), ""); err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	unread, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("unread list: %v", err)
	}
	if got := subjectList(unread.Messages); got != "m5,m4,m2,m1" {
		t.Fatalf("unread subjects = %s", got)
	}
	all, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("all list: %v", err)
	}
	for _, item := range all.Messages {
		if item.Subject == "m3" && item.ReadAt == nil {
			t.Fatal("read message still has nil read_at in inbox list")
		}
	}
	foreign, err := svc.ListInbox(ctx, testAgentB, InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("foreign list: %v", err)
	}
	if len(foreign.Messages) != 1 || foreign.Messages[0].ReadAt != nil {
		t.Fatalf("other mailbox state changed: %#v", foreign.Messages)
	}
	// The default limit is 20.
	store.listCalls = nil
	if _, err := svc.ListInbox(ctx, testAgentA, InboxQuery{}); err != nil {
		t.Fatalf("default limit: %v", err)
	}
	if len(store.listCalls) != 1 || store.listCalls[0].limit != defaultInboxLimit {
		t.Fatalf("default limit call = %#v", store.listCalls)
	}
}

func TestListInboxNextCursorOnlyWhenMore(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailbox := store.seedMailbox(testAgentA, "clink-test")
	for i := 0; i < 4; i++ {
		store.seedMessage(mailbox.ID, Message{Subject: fmt.Sprintf("m%d", i)})
	}
	page1, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if page1.NextCursor == "" {
		t.Fatal("expected a next cursor with 4 messages and limit 2")
	}
	page2, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.NextCursor != "" {
		t.Fatalf("exact last page = %#v, want 2 messages and empty next_cursor", page2)
	}
}

func TestMailboxIsolationInboxReadAndCursor(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	store.seedQuotaSubject(testAgentA, 2)
	primary := store.addMailbox(testAgentA, "alpha-primary", "agtim.xyz", true, testNow.Add(-3*time.Hour))
	secondary := store.addMailbox(testAgentA, "beta-second", "agtim.xyz", false, testNow.Add(-2*time.Hour))
	foreign := store.seedMailbox(testAgentB, "gamma-foreign")

	p1 := store.seedMessage(primary.ID, Message{Subject: "p1", TextBody: "p1"})
	s1 := store.seedMessage(secondary.ID, Message{Subject: "s1", TextBody: "s1"})
	p2 := store.seedMessage(primary.ID, Message{Subject: "p2", TextBody: "p2"})
	s2 := store.seedMessage(secondary.ID, Message{Subject: "s2", TextBody: "s2"})

	// Primary is the default.
	primaryPage, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "1"})
	if err != nil || subjectList(primaryPage.Messages) != "p2" || primaryPage.NextCursor == "" {
		t.Fatalf("default primary inbox = %#v, %v", primaryPage, err)
	}
	if page, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", MailboxID: primary.ID.String()}); err != nil || subjectList(page.Messages) != "p2,p1" {
		t.Fatalf("explicit primary inbox = %#v, %v", page, err)
	}
	if page, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", MailboxID: secondary.ID.String()}); err != nil || subjectList(page.Messages) != "s2,s1" {
		t.Fatalf("secondary inbox = %#v, %v", page, err)
	}
	// A mailbox owned by another Agent is indistinguishable from an unknown id.
	_, err = svc.ListInbox(ctx, testAgentA, InboxQuery{MailboxID: foreign.ID.String()})
	domainErr := requireServiceError(t, err, CodeNotFound, "")
	if domainErr.Message != "mailbox not found" {
		t.Fatalf("foreign inbox message = %q", domainErr.Message)
	}
	_, err = svc.ListInbox(ctx, testAgentA, InboxQuery{MailboxID: uuid.NewString()})
	requireServiceError(t, err, CodeNotFound, "")

	// A cursor issued for the primary mailbox is not valid on the secondary.
	_, err = svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "1", Cursor: primaryPage.NextCursor, MailboxID: secondary.ID.String()})
	requireServiceError(t, err, CodeInvalidArgument, "cursor")

	// Reading defaults to primary: a secondary message id is not found and is
	// not marked read.
	_, err = svc.GetMessage(ctx, testAgentA, ExternalMessageID(s2.ID), "")
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.GetMessage(ctx, testAgentA, ExternalMessageID(s2.ID), primary.ID.String())
	requireServiceError(t, err, CodeNotFound, "")
	if readState := store.messages[secondary.ID]; len(readState) != 2 || readState[1].message.ReadAt != nil {
		t.Fatalf("secondary message was marked read by an isolated lookup: %#v", readState)
	}
	// Explicit mailbox_id allows reading the secondary message.
	read, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(s2.ID), secondary.ID.String())
	if err != nil || read.ReadAt == nil || read.ID != s2.ID {
		t.Fatalf("read secondary = %#v, %v", read, err)
	}
	// A foreign mailbox id or malformed id is 404 for message reads.
	_, err = svc.GetMessage(ctx, testAgentA, ExternalMessageID(p1.ID), foreign.ID.String())
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.GetMessage(ctx, testAgentA, ExternalMessageID(p1.ID), "not-a-uuid")
	requireServiceError(t, err, CodeNotFound, "")
	// Primary message read still works with and without mailbox_id.
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(p2.ID), primary.ID.String()); err != nil {
		t.Fatalf("read primary by mailbox_id: %v", err)
	}
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(p1.ID), ""); err != nil {
		t.Fatalf("read primary by default: %v", err)
	}
	_ = s1
}

func TestGetMessageMarksReadAndIsolatesMailboxes(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "clink-test")
	mailboxB := store.seedMailbox(testAgentB, "other-prefix")
	msgA := store.seedMessage(mailboxA.ID, Message{Subject: "mine", To: []string{mailboxA.Address}, TextBody: "mine"})
	msgB := store.seedMessage(mailboxB.ID, Message{Subject: "theirs", To: []string{mailboxB.Address}, TextBody: "theirs"})

	// A cannot read B's message, an unknown UUID, or a malformed id. None of
	// those probes may mark B's message read.
	for _, rawID := range []string{
		ExternalMessageID(msgB.ID),
		ExternalMessageID(uuid.New()),
		"msg_not-a-uuid",
		"not-a-message-id",
	} {
		_, err := svc.GetMessage(ctx, testAgentA, rawID, "")
		domainErr := requireServiceError(t, err, CodeNotFound, "")
		if domainErr.Message != "message not found" {
			t.Fatalf("GetMessage(%q) message = %q", rawID, domainErr.Message)
		}
	}
	if store.messages[mailboxB.ID][0].message.ReadAt != nil {
		t.Fatal("probing B's message marked it read")
	}

	first, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(msgA.ID), "")
	if err != nil {
		t.Fatalf("GetMessage own: %v", err)
	}
	if first.ReadAt == nil || !first.ReadAt.Equal(testNow) {
		t.Fatalf("ReadAt = %v, want %v", first.ReadAt, testNow)
	}
	if first.ID != msgA.ID {
		t.Fatalf("message id = %v, want %v", first.ID, msgA.ID)
	}
	second, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(msgA.ID), mailboxA.ID.String())
	if err != nil {
		t.Fatalf("GetMessage by mailbox_id: %v", err)
	}
	if second.ReadAt == nil || !second.ReadAt.Equal(*first.ReadAt) {
		t.Fatalf("second read changed read_at: %v -> %v", first.ReadAt, second.ReadAt)
	}

	// An Agent without a mailbox still gets the generic message-not-found
	// error for a valid id.
	msgC := store.seedMessage(uuid.New(), Message{Subject: "orphan"})
	if _, err := svc.GetMessage(ctx, "agt_no_mailbox_yet", ExternalMessageID(msgC.ID), ""); err == nil {
		t.Fatal("expected not found for agent without mailbox")
	} else {
		requireServiceError(t, err, CodeNotFound, "")
	}

	// Two probes carry parseable ids and reach the mailbox-scoped store method
	// (B's id and an unknown id); both return not found because the fake, like
	// the SQL adapter, scopes lookup by mailbox_id.
	if len(store.markReadCalls) != 4 {
		t.Fatalf("MarkReadAndGet calls = %d, want 4", len(store.markReadCalls))
	}
}

func TestInboundRoutesToClaimedMailboxesAndIgnoresOthers(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "alice")
	mailboxB := store.seedMailbox(testAgentB, "bob")

	pdf := []byte("%PDF-1.4 fake attachment")
	raw := inboundMultipartRaw(
		"Alice@AGTIM.XYZ, missing@agtim.xyz, outsider@example.com",
		"Bob@agtim.xyz, ALICE@agtim.xyz",
		"Body text",
		pdf,
	)
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 2 || result.Ignored != 2 {
		t.Fatalf("result = %+v, want delivered=2 ignored=2", result)
	}
	if len(store.deliveries) != 1 {
		t.Fatalf("deliveries = %d, want 1 transaction", len(store.deliveries))
	}
	delivery := store.deliveries[0]
	if len(delivery.mailboxIDs) != 2 || delivery.mailboxIDs[0] != mailboxA.ID || delivery.mailboxIDs[1] != mailboxB.ID {
		t.Fatalf("delivery mailbox ids = %v, want [%v %v]", delivery.mailboxIDs, mailboxA.ID, mailboxB.ID)
	}
	message := delivery.message
	if !bytes.Equal(message.Raw, raw) {
		t.Fatal("stored raw MIME differs from the original bytes")
	}
	if message.Subject != "inbound test" || message.MessageIDHeader != "<multi@example.com>" {
		t.Fatalf("subject/message-id = %q / %q", message.Subject, message.MessageIDHeader)
	}
	if message.FromAddress != "Sender@Example.COM" || message.FromName != "Sender" {
		t.Fatalf("from = %q <%q>", message.FromName, message.FromAddress)
	}
	wantTo := []string{"alice@agtim.xyz", "missing@agtim.xyz", "outsider@example.com"}
	wantCc := []string{"bob@agtim.xyz", "alice@agtim.xyz"}
	if fmt.Sprint(message.To) != fmt.Sprint(wantTo) || fmt.Sprint(message.Cc) != fmt.Sprint(wantCc) {
		t.Fatalf("to/cc = %v / %v", message.To, message.Cc)
	}
	if message.TextBody != "Body text" || message.Snippet != "Body text" {
		t.Fatalf("text/snippet = %q / %q", message.TextBody, message.Snippet)
	}
	if len(message.Attachments) != 1 {
		t.Fatalf("attachments = %#v", message.Attachments)
	}
	attachment := message.Attachments[0]
	if attachment.Filename != "report.pdf" || attachment.ContentType != "application/pdf" || attachment.Size != int64(len(pdf)) {
		t.Fatalf("attachment = %#v", attachment)
	}
	if message.Headers["Subject"] == nil {
		t.Fatal("headers were not preserved")
	}

	// Both mailboxes have a copy, with independent read state at the service
	// boundary.
	for _, mailbox := range []Mailbox{mailboxA, mailboxB} {
		page, err := svc.ListInbox(ctx, mailbox.OwnerAccountID, InboxQuery{})
		if err != nil {
			t.Fatalf("ListInbox(%s): %v", mailbox.OwnerAccountID, err)
		}
		if len(page.Messages) != 1 || page.Messages[0].Subject != "inbound test" || !page.Messages[0].HasAttachments {
			t.Fatalf("mailbox %s inbox = %#v", mailbox.OwnerAccountID, page.Messages)
		}
	}
	alicePage, err := svc.ListInbox(ctx, testAgentA, InboxQuery{})
	if err != nil {
		t.Fatalf("ListInbox A: %v", err)
	}
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(alicePage.Messages[0].ID), ""); err != nil {
		t.Fatalf("read A copy: %v", err)
	}
	bobPage, err := svc.ListInbox(ctx, testAgentB, InboxQuery{UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("ListInbox B unread: %v", err)
	}
	if len(bobPage.Messages) != 1 {
		t.Fatal("reading A's copy affected B's unread state")
	}
}

func TestInboundDeliversExistingDomainOutsideAllowedList(t *testing.T) {
	store := newFakeStore(testNow)
	svc := New(store, Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io"},
		DefaultDomain:  "agtim.io",
		Now:            func() time.Time { return testNow },
	})
	legacy := store.seedMailbox(testAgentA, "legacy")
	raw := []byte("From: sender@example.com\r\nTo: " + legacy.Address + "\r\nSubject: old domain\r\n\r\nbody")
	result, err := svc.Inbound(context.Background(), raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 1 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want delivered=1 ignored=0", result)
	}
	if len(store.deliveries) != 1 || len(store.deliveries[0].mailboxIDs) != 1 || store.deliveries[0].mailboxIDs[0] != legacy.ID {
		t.Fatalf("deliveries = %#v", store.deliveries)
	}
}

func TestInboundDeliversToReadOnlyMailboxes(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	store.seedQuotaSubject(testAgentA, 1)
	primary := store.addMailbox(testAgentA, "alice-one", "agtim.xyz", true, testNow.Add(-2*time.Hour))
	secondary := store.addMailbox(testAgentA, "alice-two", "agtim.xyz", false, testNow.Add(-time.Hour))
	// An expired grant must not contribute capacity.
	store.seedGrant(QuotaGrant{
		OwnerAccountID: testAgentA, Quantity: 5, Source: "mailpay", OrderID: "mord_exp", OrderLineID: "line_1",
		StartsAt: testNow.Add(-3 * time.Hour), ExpiresAt: testNow.Add(-time.Hour), IdempotencyKey: "key_exp",
	})

	raw := []byte("From: sender@example.com\r\nTo: " + primary.Address + ", " + secondary.Address +
		"\r\nCc: " + strings.ToUpper(secondary.Address) + "\r\nSubject: readonly\r\n\r\nbody")
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 2 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want delivered=2 ignored=0", result)
	}
	if len(store.deliveries) != 1 || len(store.deliveries[0].mailboxIDs) != 2 ||
		store.deliveries[0].mailboxIDs[0] != primary.ID || store.deliveries[0].mailboxIDs[1] != secondary.ID {
		t.Fatalf("deliveries = %#v, want primary and read-only secondary", store.deliveries)
	}
	if len(store.messages[primary.ID]) != 1 || len(store.messages[secondary.ID]) != 1 {
		t.Fatal("both active and read-only mailboxes must store the message")
	}
}

func TestInboundCountsOnlyUnresolvedRecipientsAsIgnored(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	store.seedMailbox(testAgentA, "alice")

	raw := []byte(strings.Join([]string{
		"From: sender@example.com",
		"To: nobody@agtim.xyz, someone@example.com, nobody@agtim.xyz",
		"Cc: Nobody@AGTIM.XYZ",
		"Subject: unknown recipients",
		"",
		"body",
	}, "\r\n"))
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 0 || result.Ignored != 2 {
		t.Fatalf("result = %+v, want delivered=0 ignored=2", result)
	}
	if len(store.deliveries) != 0 {
		t.Fatalf("deliveries = %d, want 0", len(store.deliveries))
	}
}

func TestInboundNoRecipientsIsAcceptedWithoutWrite(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	raw := []byte("From: sender@example.com\r\nSubject: no recipients\r\n\r\nbody")
	result, err := svc.Inbound(context.Background(), raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 0 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want 0/0", result)
	}
	if len(store.deliveries) != 0 {
		t.Fatal("mail without recipients must not write messages")
	}
}

func TestInboundMalformedBodyStillDelivers(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	raw := []byte(strings.Join([]string{
		"From: sender@example.com",
		"To: alice@agtim.xyz",
		"Subject: malformed body",
		"Content-Type: multipart/mixed; boundary=missing",
		"",
		"this is not multipart at all",
	}, "\r\n"))
	result, err := svc.Inbound(context.Background(), raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 1 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want 1/0", result)
	}
	if len(store.deliveries) != 1 || store.deliveries[0].message.Subject != "malformed body" {
		t.Fatalf("deliveries = %#v", store.deliveries)
	}
	if !bytes.Equal(store.deliveries[0].message.Raw, raw) {
		t.Fatal("malformed body raw bytes were not preserved")
	}
}

func TestInboundUnreadableHeadersReturnsInvalidArgument(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	_, err := svc.Inbound(context.Background(), []byte("not a header line\r\n\r\nbody"))
	domainErr := requireServiceError(t, err, CodeInvalidArgument, "")
	if domainErr.Message != "unable to parse message headers" {
		t.Fatalf("message = %q", domainErr.Message)
	}
	if len(store.deliveries) != 0 {
		t.Fatal("unreadable headers must not deliver")
	}
}

func TestInboundStoreFailureSurfaces(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")
	store.insertMessagesErr = errors.New("insert failed")

	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\nSubject: x\r\n\r\nbody")
	if _, err := svc.Inbound(context.Background(), raw); err == nil {
		t.Fatal("expected store error")
	} else {
		var domainErr *Error
		if errors.As(err, &domainErr) {
			t.Fatalf("store error must not masquerade as a domain error: %v", err)
		}
	}
}

func inboundMultipartRaw(to, cc, body string, attachment []byte) []byte {
	const boundary = "svc-boundary"
	lines := []string{
		"From: Sender <Sender@Example.COM>",
		"To: " + to,
		"Cc: " + cc,
		"Subject: inbound test",
		"Message-ID: <multi@example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="svc-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(body)),
		"--" + boundary,
		"Content-Type: application/pdf",
		`Content-Disposition: attachment; filename="report.pdf"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString(attachment),
		"--" + boundary + "--",
		"",
	}
	return []byte(strings.Join(lines, "\r\n"))
}

func subjectList(messages []InboxMessage) string {
	subjects := make([]string, 0, len(messages))
	for _, message := range messages {
		subjects = append(subjects, message.Subject)
	}
	return strings.Join(subjects, ",")
}
