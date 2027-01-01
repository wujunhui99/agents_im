//go:build integration

package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// 048 raises the default free mailbox base_quantity from 2 to 3 for existing
// Agents (issue #727). On a real PostgreSQL this verifies:
//   - migration 048 can be applied repeatedly without error;
//   - quota_subjects rows frozen at 2 become 3 exactly once;
//   - rows already at 3 or at a custom value (7) are not rewritten;
//   - an Agent with mailboxes but no quota_subjects row gets base 3;
//   - new rows relying on the column default get base 3;
//   - existing mailboxes and grants are untouched (grandfathered).
//
// Requires a migrated local database (044, 045, 047 applied):
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db -run MailboxFreeQuotaMigrationIntegration -count=1
func TestMailboxFreeQuotaMigrationIntegration(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/048_mailbox_free_quota_three.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	// Run everything in one transaction and roll back so the shared test
	// database keeps its migrated state and no seeded rows survive.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	var legacyColumn bool
	if err := tx.QueryRowContext(ctx, `
select exists (
  select 1 from information_schema.columns
  where table_schema = 'mail' and table_name = 'quota_subjects' and column_name = 'agent_id'
)`).Scan(&legacyColumn); err != nil {
		t.Fatalf("check legacy quota column: %v", err)
	}
	if !legacyColumn {
		// Migration 059 renamed the mailbox/quota ownership columns to
		// owner_account_id (human-owned mail). Re-applying the historical 048
		// SQL after that rename is not a valid operation; the migration file is
		// immutable and remains covered by static contract tests.
		t.Skip("schema is post-059 (owner_account_id); historical 048 re-apply not applicable")
	}
	apply := func(attempt string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}

	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("itq%d", uniq)
	oldAgent := "agt_it_old_" + prefix
	alreadyAgent := "agt_it_new_" + prefix
	customAgent := "agt_it_custom_" + prefix
	missingAgent := "agt_it_missing_" + prefix
	defaultAgent := "agt_it_default_" + prefix
	if _, err := tx.ExecContext(ctx, `
insert into mail.quota_subjects (agent_id, base_quantity) values ($1, 2), ($2, 3), ($3, 7)
`, oldAgent, alreadyAgent, customAgent); err != nil {
		t.Fatalf("seed quota subjects: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `
insert into mail.mailboxes (agent_id, address, prefix, domain, is_primary)
values ($1, $2, $3, 'agtim.io', true)
`, missingAgent, prefix+"-legacy@agtim.io", prefix+"-legacy"); err != nil {
		t.Fatalf("seed mailbox without subject: %v", err)
	}
	var grantID string
	if err := tx.QueryRowContext(ctx, `
insert into mail.quota_grants
  (agent_id, quantity, source, order_id, order_line_id, starts_at, expires_at, idempotency_key)
values ($1, 2, 'mailpay', $2, 'line_1', now() - interval '1 hour', now() + interval '1 hour', $3)
returning grant_id::text
`, oldAgent, "mord_"+prefix, "it:quota:"+prefix).Scan(&grantID); err != nil {
		t.Fatalf("seed grant: %v", err)
	}

	apply("first")
	apply("second")

	baseOf := func(agentID string) int {
		t.Helper()
		var base int
		if err := tx.QueryRowContext(ctx,
			`select base_quantity from mail.quota_subjects where agent_id = $1`, agentID).Scan(&base); err != nil {
			t.Fatalf("read base_quantity for %s: %v", agentID, err)
		}
		return base
	}
	if got := baseOf(oldAgent); got != 3 {
		t.Fatalf("upgraded base_quantity = %d, want 3", got)
	}
	if got := baseOf(alreadyAgent); got != 3 {
		t.Fatalf("already-3 base_quantity = %d, want 3", got)
	}
	if got := baseOf(customAgent); got != 7 {
		t.Fatalf("custom base_quantity = %d, want 7 (untouched)", got)
	}
	if got := baseOf(missingAgent); got != 3 {
		t.Fatalf("missing quota subject base_quantity = %d, want 3", got)
	}

	// New rows relying on the column default get 3 after the migration.
	if _, err := tx.ExecContext(ctx,
		`insert into mail.quota_subjects (agent_id) values ($1)`, defaultAgent); err != nil {
		t.Fatalf("insert subject relying on default: %v", err)
	}
	if got := baseOf(defaultAgent); got != 3 {
		t.Fatalf("default base_quantity = %d, want 3", got)
	}

	// Existing mailboxes and grants are grandfathered untouched.
	var mailboxAddress string
	if err := tx.QueryRowContext(ctx, `
select m.address from mail.mailboxes m where m.agent_id = $1`, missingAgent).Scan(&mailboxAddress); err != nil {
		t.Fatalf("read grandfathered mailbox: %v", err)
	}
	if mailboxAddress != prefix+"-legacy@agtim.io" {
		t.Fatalf("grandfathered mailbox address = %q", mailboxAddress)
	}
	var grantQuantity int
	if err := tx.QueryRowContext(ctx, `
select quantity from mail.quota_grants where grant_id = $1::uuid`, grantID).Scan(&grantQuantity); err != nil {
		t.Fatalf("read grandfathered grant: %v", err)
	}
	if grantQuantity != 2 {
		t.Fatalf("grandfathered grant quantity = %d, want 2", grantQuantity)
	}

	// A third application remains a no-op.
	apply("third")
	if got := baseOf(oldAgent); got != 3 {
		t.Fatalf("base_quantity after third apply = %d, want 3", got)
	}
}
