//go:build integration

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

func freePoolIntegrationDSN(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("MAILBOX_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("MAILBOX_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	return dsn
}

func seedAccount(t *testing.T, ctx context.Context, postgres *PostgresStore, accountID string, accountType int, publicID string) {
	t.Helper()
	if _, err := postgres.pool.Exec(ctx, `
insert into accounts (account_id, account_type, email_normalized, public_id)
values ($1, $2, '', $3)`, accountID, accountType, publicID); err != nil {
		t.Fatalf("seed account %s: %v", accountID, err)
	}
}

// TestPostgresUserFreePoolClaimsAndGrandfathering exercises issue #740 on a
// real PostgreSQL database: new owned Agents freeze base 1, concurrent claims
// across owned Agents obey the per-owner suffix/free pool limits, ownerless
// legacy behavior is preserved, and grandfathered existing mailboxes stay
// active while new free claims are denied.
func TestPostgresUserFreePoolClaimsAndGrandfathering(t *testing.T) {
	dsn := freePoolIntegrationDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:14]
	now := time.Now().UTC()

	type seededAgent struct {
		internal string
		public   string
	}
	var accountsToDelete []string
	var agentsToDelete []string
	var mailboxAgents []string
	var mailboxOwners []string
	seedOwnedAgent := func(suffix, ownerInternal string) seededAgent {
		t.Helper()
		internal := "agt_it_" + suffix + "_" + nonce
		var public string
		if err := postgres.pool.QueryRow(ctx, `select agents_im_public_id('agt')`).Scan(&public); err != nil {
			t.Fatalf("mint agent public id: %v", err)
		}
		seedAccount(t, ctx, postgres, internal, 2, public)
		accountsToDelete = append(accountsToDelete, internal)
		mailboxAgents = append(mailboxAgents, public)
		agentsToDelete = append(agentsToDelete, internal)
		if _, err := postgres.pool.Exec(ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, internal, ownerInternal); err != nil {
			t.Fatalf("seed agent owner: %v", err)
		}
		return seededAgent{internal: internal, public: public}
	}
	seedOwner := func(suffix string) string {
		t.Helper()
		internal := "hum_it_" + suffix + "_" + nonce
		var public string
		if err := postgres.pool.QueryRow(ctx, `select agents_im_public_id('hum')`).Scan(&public); err != nil {
			t.Fatalf("mint owner public id: %v", err)
		}
		seedAccount(t, ctx, postgres, internal, 1, public)
		accountsToDelete = append(accountsToDelete, internal)
		mailboxOwners = append(mailboxOwners, internal)
		return internal
	}
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelCleanup()
		if len(mailboxAgents) > 0 {
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.mailboxes where owner_account_id = any($1::text[])`, mailboxAgents)
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_grants where owner_account_id = any($1::text[])`, mailboxAgents)
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_subjects where owner_account_id = any($1::text[])`, mailboxAgents)
		}
		if len(mailboxOwners) > 0 {
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.mailboxes where owner_account_id = any($1::text[])`, mailboxOwners)
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_grants where owner_account_id = any($1::text[])`, mailboxOwners)
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from mail.quota_subjects where owner_account_id = any($1::text[])`, mailboxOwners)
		}
		if len(agentsToDelete) > 0 {
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from agent_owners where agent_account_id = any($1::text[])`, agentsToDelete)
		}
		if len(accountsToDelete) > 0 {
			_, _ = postgres.pool.Exec(cleanupCtx, `delete from accounts where account_id = any($1::text[])`, accountsToDelete)
		}
	})
	svc := service.New(postgres, service.Options{
		Domain:         "agtim.io",
		AllowedDomains: []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain:  "agtim.io",
		FreeQuota:      3,
		Now:            func() time.Time { return now },
	})

	// --- Owner 1: three owned Agents claim the three distinct free suffixes. ---
	owner1 := seedOwner("owner1")
	agent1 := seedOwnedAgent("a1", owner1)
	agent2 := seedOwnedAgent("a2", owner1)
	agent3 := seedOwnedAgent("a3", owner1)
	agent4 := seedOwnedAgent("a4", owner1)

	type claimOutcome struct {
		res service.ClaimResult
		err error
	}
	runConcurrentClaims := func(claims []struct{ agent, prefix, domain string }) []claimOutcome {
		t.Helper()
		outcomes := make([]claimOutcome, len(claims))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range claims {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				res, err := svc.Claim(ctx, claims[i].agent, claims[i].prefix, claims[i].domain)
				outcomes[i] = claimOutcome{res: res, err: err}
			}()
		}
		close(start)
		wg.Wait()
		return outcomes
	}

	distinct := []struct{ agent, prefix, domain string }{
		{agent1.public, "o1a-" + nonce, "agtsi.xyz"},
		{agent2.public, "o1b-" + nonce, "agenticim.xyz"},
		{agent3.public, "o1c-" + nonce, "agtrsi.xyz"},
	}
	distinctOut := runConcurrentClaims(distinct)
	for i, out := range distinctOut {
		if out.err != nil {
			t.Fatalf("distinct free claim %d failed: %v", i, out.err)
		}
		if !out.res.Mailbox.IsFree || out.res.Mailbox.Status != service.MailboxStatusActive ||
			out.res.Quota.BaseQuantity != 3 || out.res.Quota.ServiceCapacity != 3 {
			t.Fatalf("distinct free claim %d = %#v quota=%#v", i, out.res.Mailbox, out.res.Quota)
		}
	}
	// A 4th owned Agent cannot get a free mailbox: every suffix/owner-pool slot is used.
	if _, err := svc.Claim(ctx, agent4.public, "o1d-"+nonce, "agtsi.xyz"); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("4th free claim duplicate suffix error = %v", err)
	}
	if _, err := svc.Claim(ctx, agent4.public, "o1d-"+nonce, "agtim.io"); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("4th free claim paid-only domain error = %v", err)
	}
	// Paid grant on agent4 allows an extra mailbox; it is recorded as paid.
	if _, err := svc.CreateGrant(ctx, service.GrantRequest{
		OwnerAccountID: agent4.public, Quantity: 1, Source: "mailpay", OrderID: "mord_o1_" + nonce,
		OrderLineID: "line_1", StartsAt: now.Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), IdempotencyKey: "it:o1:" + nonce,
	}); err != nil {
		t.Fatalf("CreateGrant agent4: %v", err)
	}
	paid4, err := svc.Claim(ctx, agent4.public, "o1d-"+nonce, "agtim.io")
	if err != nil || paid4.Mailbox.IsFree || paid4.Mailbox.Status != service.MailboxStatusActive || paid4.Quota.BaseQuantity != 3 {
		t.Fatalf("agent4 paid claim = %#v, %v", paid4, err)
	}

	// --- Owner 2: concurrent same-suffix claims serialize on the owner lock. ---
	owner2 := seedOwner("owner2")
	agentB1 := seedOwnedAgent("b1", owner2)
	agentB2 := seedOwnedAgent("b2", owner2)
	agentB3 := seedOwnedAgent("b3", owner2)
	sameSuffix := []struct{ agent, prefix, domain string }{
		{agentB1.public, "o2a-" + nonce, "agtsi.xyz"},
		{agentB2.public, "o2b-" + nonce, "agtsi.xyz"},
		{agentB3.public, "o2c-" + nonce, "agtsi.xyz"},
	}
	sameOut := runConcurrentClaims(sameSuffix)
	successes := 0
	for i, out := range sameOut {
		if out.err == nil {
			successes++
			if !out.res.Mailbox.IsFree {
				t.Fatalf("same-suffix success %d was not free: %#v", i, out.res.Mailbox)
			}
			continue
		}
		if !integrationError(out.err, service.CodeQuotaExceeded, "domain") {
			t.Fatalf("same-suffix losing claim %d error = %v", i, out.err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent same-suffix free claims succeeded = %d, want 1", successes)
	}
	// A losing Agent still has its own free slot on an unused suffix (the paid
	// duplicate on agtsi.xyz does not consume it).
	var loser, winner string
	for i := range sameSuffix {
		if sameOut[i].err != nil {
			loser = sameSuffix[i].agent
		} else {
			winner = sameSuffix[i].agent
		}
	}
	_ = winner
	if _, err := svc.CreateGrant(ctx, service.GrantRequest{
		OwnerAccountID: loser, Quantity: 1, Source: "mailpay", OrderID: "mord_o2_" + nonce,
		OrderLineID: "line_1", StartsAt: now.Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), IdempotencyKey: "it:o2:" + nonce,
	}); err != nil {
		t.Fatalf("CreateGrant loser: %v", err)
	}
	paidLoser, err := svc.Claim(ctx, loser, "o2paid-"+nonce, "agtsi.xyz")
	if err != nil || paidLoser.Mailbox.IsFree {
		t.Fatalf("loser paid duplicate = %#v, %v", paidLoser, err)
	}
	freeLoser, err := svc.Claim(ctx, loser, "o2free-"+nonce, "agenticim.xyz")
	if err != nil || !freeLoser.Mailbox.IsFree || freeLoser.Mailbox.Status != service.MailboxStatusActive {
		t.Fatalf("loser free unused suffix = %#v, %v", freeLoser, err)
	}

	// --- Ownerless legacy Agent keeps the per-Agent 3 free suffix rule. ---
	legacyAgent := "agt_it_legacy_" + nonce
	mailboxAgents = append(mailboxAgents, legacyAgent)
	for _, domain := range []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"} {
		res, err := svc.Claim(ctx, legacyAgent, "legacy-"+strings.Split(domain, ".")[0]+"-"+nonce, domain)
		if err != nil || !res.Mailbox.IsFree || res.Quota.BaseQuantity != 3 {
			t.Fatalf("ownerless legacy claim %s = %#v, %v", domain, res, err)
		}
	}
	if _, err := svc.Claim(ctx, legacyAgent, "legacy-paid-"+nonce, "agtim.io"); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("ownerless paid-only claim error = %v", err)
	}

	// --- Grandfathered existing owned Agent (old base 3, existing mailboxes). ---
	owner3 := seedOwner("owner3")
	grand := seedOwnedAgent("grand", owner3)
	if _, err := postgres.pool.Exec(ctx, `
insert into mail.quota_subjects (owner_account_id, base_quantity) values ($1, 3)`, owner3); err != nil {
		t.Fatalf("seed grandfathered quota subject: %v", err)
	}
	grandMailboxes := []struct {
		prefix, domain string
		primary, free  bool
	}{
		{"grand-a-" + nonce, "agtsi.xyz", true, true},
		{"grand-b-" + nonce, "agenticim.xyz", false, true},
		{"grand-c-" + nonce, "agtrsi.xyz", false, true},
	}
	for i, mailbox := range grandMailboxes {
		if _, err := postgres.pool.Exec(ctx, `
insert into mail.mailboxes (owner_account_id, address, prefix, domain, is_primary, is_free, created_at)
values ($1, $2, $3, $4, $5, $6, $7)`,
			owner3, mailbox.prefix+"@"+mailbox.domain, mailbox.prefix, mailbox.domain,
			mailbox.primary, mailbox.free, now.Add(time.Duration(i-3)*time.Hour)); err != nil {
			t.Fatalf("seed grandfathered mailbox: %v", err)
		}
	}
	grandList, err := svc.ListMailboxes(ctx, grand.public)
	if err != nil || len(grandList.Mailboxes) != 3 {
		t.Fatalf("grandfathered ListMailboxes = %#v, %v", grandList, err)
	}
	if grandList.Quota.BaseQuantity != 3 || grandList.Quota.ServiceCapacity != 3 {
		t.Fatalf("grandfathered quota = %#v", grandList.Quota)
	}
	for _, mailbox := range grandList.Mailboxes {
		if mailbox.Status != service.MailboxStatusActive {
			t.Fatalf("grandfathered mailbox %s status = %q, want active", mailbox.Address, mailbox.Status)
		}
	}
	if _, err := svc.Claim(ctx, grand.public, "grand-new-"+nonce, "agtsi.xyz"); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("grandfathered new free claim error = %v", err)
	}
	if _, err := svc.CreateGrant(ctx, service.GrantRequest{
		OwnerAccountID: grand.public, Quantity: 1, Source: "mailpay", OrderID: "mord_o3_" + nonce,
		OrderLineID: "line_1", StartsAt: now.Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), IdempotencyKey: "it:o3:" + nonce,
	}); err != nil {
		t.Fatalf("CreateGrant grandfathered: %v", err)
	}
	grandPaid, err := svc.Claim(ctx, grand.public, "grand-paid-"+nonce, "agtim.io")
	if err != nil || grandPaid.Mailbox.IsFree || grandPaid.Mailbox.Status != service.MailboxStatusActive {
		t.Fatalf("grandfathered paid claim = %#v, %v", grandPaid, err)
	}
	grandAfter, err := svc.ListMailboxes(ctx, grand.public)
	if err != nil || len(grandAfter.Mailboxes) != 4 {
		t.Fatalf("grandfathered after paid = %#v, %v", grandAfter, err)
	}
	for _, mailbox := range grandAfter.Mailboxes {
		if mailbox.Status != service.MailboxStatusActive {
			t.Fatalf("grandfathered mailbox %s status after paid = %q", mailbox.Address, mailbox.Status)
		}
	}
}

// TestPostgresMigration051RerunAndGrandfatheringBackfill applies migration 051
// inside a transaction against a schema that already has 044..050, verifies the
// one-time is_free backfill rule, then re-applies 051 and verifies that rerunning
// changes nothing (including a post-migration paid row that must stay false).
// Everything is rolled back so the shared test database is untouched.
func TestPostgresMigration051RerunAndGrandfatheringBackfill(t *testing.T) {
	dsn := freePoolIntegrationDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	var legacyMailboxColumn bool
	if err := postgres.pool.QueryRow(ctx, `
select exists (
  select 1 from information_schema.columns
  where table_schema = 'mail' and table_name = 'quota_subjects' and column_name = 'agent_id'
)`).Scan(&legacyMailboxColumn); err != nil {
		t.Fatalf("check legacy quota column: %v", err)
	}
	if !legacyMailboxColumn {
		t.Skip("schema is post-059 (owner_account_id); historical 051 re-apply not applicable")
	}

	migrationPath := filepath.Join("..", "..", "..", "..", "db", "migrations", "051_mailbox_user_free_pool.sql")
	body, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration 051: %v", err)
	}
	migration := string(body)

	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:14]
	tx, err := postgres.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin migration test tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(740051)`); err != nil {
		t.Fatalf("lock migration test: %v", err)
	}
	old := time.Now().UTC().Add(-24 * time.Hour)
	agentCap := "agt_it_migcap_" + nonce
	agentTwo := "agt_it_migtwo_" + nonce
	agentDefault := "agt_it_migdef_" + nonce
	if _, err := tx.Exec(ctx, `
insert into mail.quota_subjects (owner_account_id, base_quantity) values ($1, 3), ($2, 2)`,
		agentCap, agentTwo); err != nil {
		t.Fatalf("seed migration quota subjects: %v", err)
	}
	insertOldMailbox := func(agentID, prefix, domain string, primary bool, created time.Time) {
		t.Helper()
		if _, err := tx.Exec(ctx, `
insert into mail.mailboxes (owner_account_id, address, prefix, domain, is_primary, created_at)
values ($1, $2, $3, $4, $5, $6)`,
			agentID, prefix+"@"+domain, prefix, domain, primary, created); err != nil {
			t.Fatalf("seed pre-051 mailbox %s: %v", prefix, err)
		}
	}
	// agentCap base 3: two free suffixes, duplicate oldest/newer, paid-only io.
	insertOldMailbox(agentCap, "mig-dup-old-"+nonce, "agtsi.xyz", true, old.Add(1*time.Minute))
	insertOldMailbox(agentCap, "mig-dup-new-"+nonce, "agtsi.xyz", false, old.Add(2*time.Minute))
	insertOldMailbox(agentCap, "mig-ai-"+nonce, "agenticim.xyz", false, old.Add(3*time.Minute))
	insertOldMailbox(agentCap, "mig-io-"+nonce, "agtim.io", false, old.Add(4*time.Minute))
	// agentTwo base 2: three free-suffix mailboxes -> only oldest two marked free.
	insertOldMailbox(agentTwo, "mig-two-a-"+nonce, "agtsi.xyz", true, old.Add(1*time.Minute))
	insertOldMailbox(agentTwo, "mig-two-b-"+nonce, "agenticim.xyz", false, old.Add(2*time.Minute))
	insertOldMailbox(agentTwo, "mig-two-c-"+nonce, "agtrsi.xyz", false, old.Add(3*time.Minute))
	// agentDefault has no quota_subjects row -> fallback base 3 marks all three.
	insertOldMailbox(agentDefault, "mig-def-a-"+nonce, "agtsi.xyz", true, old.Add(1*time.Minute))
	insertOldMailbox(agentDefault, "mig-def-b-"+nonce, "agenticim.xyz", false, old.Add(2*time.Minute))
	insertOldMailbox(agentDefault, "mig-def-c-"+nonce, "agtrsi.xyz", false, old.Add(3*time.Minute))

	// Simulate a pre-051 schema and run the migration body as written.
	if _, err := tx.Exec(ctx, `alter table mail.mailboxes drop column is_free`); err != nil {
		t.Fatalf("drop is_free to simulate pre-051 schema: %v", err)
	}
	if _, err := tx.Exec(ctx, migration); err != nil {
		t.Fatalf("apply migration 051 inside tx: %v", err)
	}
	isFree := func(agentID, prefix, domain string) bool {
		t.Helper()
		var free bool
		if err := tx.QueryRow(ctx, `
select is_free from mail.mailboxes where owner_account_id = $1 and address = $2`,
			agentID, prefix+"@"+domain).Scan(&free); err != nil {
			t.Fatalf("query is_free %s: %v", prefix, err)
		}
		return free
	}
	if !isFree(agentCap, "mig-dup-old-"+nonce, "agtsi.xyz") || isFree(agentCap, "mig-dup-new-"+nonce, "agtsi.xyz") {
		t.Fatal("backfill did not mark only the oldest duplicate free-suffix mailbox")
	}
	if !isFree(agentCap, "mig-ai-"+nonce, "agenticim.xyz") || isFree(agentCap, "mig-io-"+nonce, "agtim.io") {
		t.Fatal("backfill must mark agenticim free and agtim.io paid")
	}
	if !isFree(agentTwo, "mig-two-a-"+nonce, "agtsi.xyz") || !isFree(agentTwo, "mig-two-b-"+nonce, "agenticim.xyz") || isFree(agentTwo, "mig-two-c-"+nonce, "agtrsi.xyz") {
		t.Fatal("backfill must cap marked free mailboxes at the stored base_quantity 2")
	}
	for _, domain := range []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"} {
		prefix := "mig-def-" + map[string]string{"agtsi.xyz": "a", "agenticim.xyz": "b", "agtrsi.xyz": "c"}[domain] + "-" + nonce
		if !isFree(agentDefault, prefix, domain) {
			t.Fatalf("fallback base 3 should mark %s free", domain)
		}
	}
	// A row created after the migration with an explicit paid decision must stay
	// paid when the migration body is re-applied (no re-backfill).
	agentNew := "agt_it_mignew_" + nonce
	if _, err := tx.Exec(ctx, `
insert into mail.quota_subjects (owner_account_id, base_quantity) values ($1, 1)`, agentNew); err != nil {
		t.Fatalf("seed post-migration subject: %v", err)
	}
	insertOldMailbox(agentNew, "mig-new-paid-"+nonce, "agtsi.xyz", true, old.Add(10*time.Minute))
	if _, err := tx.Exec(ctx, `
update mail.mailboxes set is_free = false where owner_account_id = $1`, agentNew); err != nil {
		t.Fatalf("mark post-migration row paid: %v", err)
	}
	if _, err := tx.Exec(ctx, migration); err != nil {
		t.Fatalf("rerun migration 051: %v", err)
	}
	if isFree(agentNew, "mig-new-paid-"+nonce, "agtsi.xyz") {
		t.Fatal("rerunning migration 051 must not re-mark a post-migration paid mailbox free")
	}
	if !isFree(agentCap, "mig-dup-old-"+nonce, "agtsi.xyz") || !isFree(agentTwo, "mig-two-a-"+nonce, "agtsi.xyz") {
		t.Fatal("rerunning migration 051 changed existing free flags")
	}
	// Confirm the default change was applied (rolled back with the transaction).
	var defaultValue string
	if err := tx.QueryRow(ctx, `
select column_default from information_schema.columns
where table_schema = 'mail' and table_name = 'quota_subjects' and column_name = 'base_quantity'`).Scan(&defaultValue); err != nil {
		t.Fatalf("query base_quantity default: %v", err)
	}
	if !strings.Contains(defaultValue, "1") {
		t.Fatalf("base_quantity default = %q, want 1", defaultValue)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback migration test tx: %v", err)
	}
}
