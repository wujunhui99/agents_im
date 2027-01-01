//go:build integration

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

// TestPostgresOwnerPlanEntitlementsAndQuota exercises issue #767 owner plan
// entitlements against a real PostgreSQL database: upsert/idempotency, plan
// seat claims stacked on free base capacity, owner-wide quota, expiry-driven
// read_only derivation, recovery and revocation.
func TestPostgresOwnerPlanEntitlementsAndQuota(t *testing.T) {
	dsn := freePoolIntegrationDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:14]
	current := time.Now().UTC()

	ownerInternal := "hum_it_owner_" + nonce
	ownerPublic := "hum_itopl_" + nonce
	agentAInternal := "agt_it_opa_" + nonce
	agentAPublic := "agt_itopa_" + nonce
	agentBInternal := "agt_it_opb_" + nonce
	agentBPublic := "agt_itopb_" + nonce
	seedAccount(t, ctx, postgres, ownerInternal, 1, ownerPublic)
	seedAccount(t, ctx, postgres, agentAInternal, 2, agentAPublic)
	seedAccount(t, ctx, postgres, agentBInternal, 2, agentBPublic)
	if _, err := postgres.pool.Exec(ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $3), ($2, $3)`,
		agentAInternal, agentBInternal, ownerInternal); err != nil {
		t.Fatalf("seed agent owners: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelCleanup()
		owners := []string{ownerInternal, agentAPublic, agentBPublic}
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.mailboxes where owner_account_id = any($1::text[])`, owners)
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_grants where owner_account_id = any($1::text[])`, owners)
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_subjects where owner_account_id = any($1::text[])`, owners)
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.owner_plan_entitlements where owner_account_id = $1`, ownerInternal)
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from agent_owners where agent_account_id = any($1::text[])`, []string{agentAInternal, agentBInternal})
		_, _ = postgres.pool.Exec(cleanupCtx, `delete from accounts where account_id = any($1::text[])`,
			[]string{ownerInternal, agentAInternal, agentBInternal})
	})

	svc := service.New(postgres, service.Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		FreeQuota:      3,
		Now:            func() time.Time { return current },
	})

	planRequest := func(seats int, status, key string, starts, expires time.Time) service.OwnerPlanRequest {
		return service.OwnerPlanRequest{
			OwnerAccountID: ownerPublic,
			SubscriptionID: "sub_it_" + nonce,
			MailboxSeats:   &seats,
			Status:         status,
			StartsAt:       starts.Format(time.RFC3339Nano),
			ExpiresAt:      expires.Format(time.RFC3339Nano),
			IdempotencyKey: key,
		}
	}
	firstReq := planRequest(2, service.OwnerPlanStatusActive, "it:ownerplan:1:"+nonce, current.Add(-time.Minute), current.Add(time.Hour))
	created, err := svc.UpsertOwnerPlan(ctx, firstReq)
	if err != nil {
		t.Fatalf("UpsertOwnerPlan: %v", err)
	}
	if created.Entitlement.OwnerAccountID != ownerPublic || created.Entitlement.MailboxSeats != 2 ||
		created.Entitlement.Status != service.OwnerPlanStatusActive ||
		created.Entitlement.IdempotencyKey != firstReq.IdempotencyKey ||
		!created.Entitlement.ExpiresAt.Equal(current.Add(time.Hour)) {
		t.Fatalf("created entitlement = %#v", created.Entitlement)
	}
	// Retrying the same key+payload is idempotent.
	retried, err := svc.UpsertOwnerPlan(ctx, firstReq)
	if err != nil || retried.Entitlement != created.Entitlement {
		t.Fatalf("idempotent retry = %#v err=%v, want %#v", retried, err, created)
	}
	// Same key with different seats conflicts.
	conflict := planRequest(5, service.OwnerPlanStatusActive, "it:ownerplan:1:"+nonce, current.Add(-time.Minute), current.Add(time.Hour))
	if _, err := svc.UpsertOwnerPlan(ctx, conflict); !integrationError(err, service.CodeAlreadyExists, "idempotency_key") {
		t.Fatalf("conflicting upsert error = %v", err)
	}

	// Agent A gets a free base mailbox, then both Agents claim one paid
	// mailbox each using the two owner plan seats.
	freeA, err := svc.Claim(ctx, agentAPublic, "itpa-"+nonce, "agtsi.xyz")
	if err != nil || !freeA.Mailbox.IsFree || freeA.Mailbox.Status != service.MailboxStatusActive ||
		freeA.Quota.BaseQuantity != 3 || freeA.Quota.OwnerPlanQuantity != 2 || freeA.Quota.OwnerPlanAllocated != 2 {
		t.Fatalf("free claim with plan = %#v quota=%#v err=%v", freeA.Mailbox, freeA.Quota, err)
	}
	paidA, err := svc.Claim(ctx, agentAPublic, "itpb-"+nonce, "agtim.io")
	if err != nil || paidA.Mailbox.IsFree || paidA.Mailbox.Status != service.MailboxStatusActive ||
		paidA.Quota.OwnerPlanAllocated != 2 || paidA.Quota.PurchasedQuantity != 2 ||
		paidA.Quota.ServiceCapacity != 5 || paidA.Quota.UsedQuantity != 2 {
		t.Fatalf("agent A paid claim = %#v quota=%#v err=%v", paidA.Mailbox, paidA.Quota, err)
	}
	paidB, err := svc.Claim(ctx, agentBPublic, "itpc-"+nonce, "agtim.io")
	if err != nil || paidB.Mailbox.IsFree || paidB.Mailbox.Status != service.MailboxStatusActive ||
		paidB.Quota.BaseQuantity != 3 || paidB.Quota.OwnerPlanAllocated != 2 ||
		paidB.Quota.PurchasedQuantity != 2 || paidB.Quota.ServiceCapacity != 5 ||
		paidB.Quota.UsedQuantity != 3 {
		t.Fatalf("agent B paid claim = %#v quota=%#v err=%v", paidB.Mailbox, paidB.Quota, err)
	}
	// B's first mailbox fits its own base slot, so the owner still has one plan
	// seat left: a second plan-backed mailbox for A succeeds (using both seats),
	// and the next one is rejected.
	paidA2, err := svc.Claim(ctx, agentAPublic, "itpd-"+nonce, "agtim.io")
	if err != nil || paidA2.Mailbox.IsFree || paidA2.Mailbox.Status != service.MailboxStatusActive ||
		paidA2.Quota.OwnerPlanAllocated != 2 || paidA2.Quota.PurchasedQuantity != 2 ||
		paidA2.Quota.ServiceCapacity != 5 || paidA2.Quota.UsedQuantity != 4 {
		t.Fatalf("agent A second paid claim = %#v quota=%#v err=%v", paidA2.Mailbox, paidA2.Quota, err)
	}
	paidA3, err := svc.Claim(ctx, agentAPublic, "itpe-"+nonce, "agtim.io")
	if err != nil || paidA3.Quota.UsedQuantity != 5 || paidA3.Quota.ServiceCapacity != 5 {
		t.Fatalf("fifth pooled claim = %#v err=%v", paidA3, err)
	}
	if _, err := svc.Claim(ctx, agentAPublic, "itpf-"+nonce, "agtim.io"); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("over-capacity paid claim error = %v", err)
	}

	ownerQuota, err := svc.GetOwnerPlanQuota(ctx, ownerPublic)
	if err != nil {
		t.Fatalf("GetOwnerPlanQuota: %v", err)
	}
	if ownerQuota.OwnerAccountID != ownerPublic || ownerQuota.PlanSeats != 2 ||
		ownerQuota.PlanStatus != service.OwnerPlanStatusActive ||
		!ownerQuota.PlanExpiresAt.Equal(current.Add(time.Hour)) ||
		ownerQuota.BaseQuantity != 3 || ownerQuota.PurchasedQuantity != 2 ||
		ownerQuota.ServiceCapacity != 5 || ownerQuota.UsedQuantity != 5 ||
		ownerQuota.AvailableQuantity != 0 || ownerQuota.OverQuota != 0 {
		t.Fatalf("owner quota = %#v", ownerQuota)
	}

	// Expiry turns plan-backed overflow mailboxes read_only while preserving
	// usage and data.
	current = current.Add(2 * time.Hour)
	expiredQuota, err := svc.GetQuota(ctx, agentAPublic)
	if err != nil {
		t.Fatalf("GetQuota after expiry: %v", err)
	}
	if expiredQuota.OwnerPlanQuantity != 0 || expiredQuota.OwnerPlanAllocated != 0 ||
		expiredQuota.PurchasedQuantity != 0 || expiredQuota.ServiceCapacity != 3 ||
		expiredQuota.UsedQuantity != 5 || expiredQuota.OverQuota != 2 {
		t.Fatalf("agent A quota after expiry = %#v", expiredQuota)
	}
	listA, err := svc.ListMailboxes(ctx, agentAPublic)
	if err != nil || len(listA.Mailboxes) != 5 ||
		listA.Mailboxes[0].ID != freeA.Mailbox.ID || listA.Mailboxes[0].Status != service.MailboxStatusActive ||
		listA.Mailboxes[1].ID != paidA.Mailbox.ID || listA.Mailboxes[1].Status != service.MailboxStatusActive ||
		listA.Mailboxes[2].ID != paidB.Mailbox.ID || listA.Mailboxes[2].Status != service.MailboxStatusActive ||
		listA.Mailboxes[3].Status != service.MailboxStatusReadOnly || listA.Mailboxes[4].Status != service.MailboxStatusReadOnly {
		t.Fatalf("agent A mailboxes after expiry = %#v err=%v", listA, err)
	}
	ownerExpired, err := svc.GetOwnerPlanQuota(ctx, ownerPublic)
	if err != nil || ownerExpired.PlanSeats != 0 || ownerExpired.PlanStatus != "expired" ||
		ownerExpired.PurchasedQuantity != 0 || ownerExpired.ServiceCapacity != 3 ||
		ownerExpired.UsedQuantity != 5 || ownerExpired.OverQuota != 2 {
		t.Fatalf("owner quota after expiry = %#v err=%v", ownerExpired, err)
	}

	// A renewal (new idempotency key) restores seats and reactivates retained
	// mailboxes.
	renewal := planRequest(2, service.OwnerPlanStatusActive, "it:ownerplan:2:"+nonce, current.Add(-time.Minute), current.Add(time.Hour))
	if _, err := svc.UpsertOwnerPlan(ctx, renewal); err != nil {
		t.Fatalf("renew owner plan: %v", err)
	}
	recoveredQuota, err := svc.GetQuota(ctx, agentAPublic)
	if err != nil || recoveredQuota.OwnerPlanQuantity != 2 || recoveredQuota.OwnerPlanAllocated != 2 ||
		recoveredQuota.PurchasedQuantity != 2 || recoveredQuota.ServiceCapacity != 5 ||
		recoveredQuota.UsedQuantity != 5 || recoveredQuota.OverQuota != 0 {
		t.Fatalf("agent A quota after renewal = %#v err=%v", recoveredQuota, err)
	}
	recoveredList, err := svc.ListMailboxes(ctx, agentAPublic)
	if err != nil || len(recoveredList.Mailboxes) != 5 {
		t.Fatalf("agent A mailboxes after renewal = %#v err=%v", recoveredList, err)
	}
	for _, mailbox := range recoveredList.Mailboxes {
		if mailbox.Status != service.MailboxStatusActive {
			t.Fatalf("mailbox %s status after renewal = %q", mailbox.Address, mailbox.Status)
		}
	}

	// Revocation zeroes seats while keeping the stored expiry for display.
	revokedSeats := 0
	revoked, err := svc.UpsertOwnerPlan(ctx, service.OwnerPlanRequest{
		OwnerAccountID: ownerPublic,
		SubscriptionID: "sub_it_" + nonce,
		MailboxSeats:   &revokedSeats,
		Status:         service.OwnerPlanStatusRevoked,
		StartsAt:       current.Add(-time.Minute).Format(time.RFC3339Nano),
		ExpiresAt:      current.Add(time.Hour).Format(time.RFC3339Nano),
		IdempotencyKey: "it:ownerplan:3:" + nonce,
	})
	if err != nil || revoked.Entitlement.Status != service.OwnerPlanStatusRevoked {
		t.Fatalf("revoke owner plan = %#v err=%v", revoked, err)
	}
	revokedQuota, err := svc.GetOwnerPlanQuota(ctx, ownerPublic)
	if err != nil || revokedQuota.PlanSeats != 0 || revokedQuota.PlanStatus != service.OwnerPlanStatusRevoked ||
		!revokedQuota.PlanExpiresAt.Equal(current.Add(time.Hour)) {
		t.Fatalf("owner quota after revoke = %#v err=%v", revokedQuota, err)
	}
}

// TestPostgresMigration056RerunIsIdempotent re-applies the migration body twice
// inside a rolled-back transaction to prove CREATE ... IF NOT EXISTS and the
// guarded comments are safe to re-run.
func TestPostgresMigration056RerunIsIdempotent(t *testing.T) {
	dsn := freePoolIntegrationDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	migrationPath := filepath.Join("..", "..", "..", "..", "db", "migrations", "056_mailbox_owner_plan.sql")
	body, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration 056: %v", err)
	}
	tx, err := postgres.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin migration test tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, string(body)); err != nil {
		t.Fatalf("first apply migration 056: %v", err)
	}
	if _, err := tx.Exec(ctx, string(body)); err != nil {
		t.Fatalf("rerun migration 056: %v", err)
	}
	var count int
	if err := tx.QueryRow(ctx, `
select count(*) from information_schema.columns
where table_schema = 'mail' and table_name = 'owner_plan_entitlements'`).Scan(&count); err != nil {
		t.Fatalf("query column count: %v", err)
	}
	if count != 8 {
		t.Fatalf("owner_plan_entitlements columns = %d, want 8", count)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback migration test tx: %v", err)
	}
}
