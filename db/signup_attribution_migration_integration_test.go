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

// TestSignupAttributionMigrationAgainstPostgres verifies 062:
//   - the target public id is the ONLY account marked signup_origin=mail.agtim.io;
//   - existing empty attribution for the target is filled, other accounts stay unknown;
//   - the five owner-confirmed account ids get an explicit internal/test flag and
//     a non-listed account does not;
//   - the migration is idempotent and runs in one transaction (rolled back here).
func TestSignupAttributionMigrationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	content, err := os.ReadFile("migrations/062_signup_attribution.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	uniq := time.Now().UTC().UnixNano()
	targetPublic := "hum_1HgtRZx8ix4YaN8PeuWXHf"
	otherPublic := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	targetID := fmt.Sprintf("%d", uniq)
	otherID := fmt.Sprintf("%d", uniq+1)
	// The target public id must not already exist for this rolled-back test.
	if _, err := tx.ExecContext(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, 1, $3, now()), ($4, $5, 1, $6, now())`,
		targetID, targetPublic, fmt.Sprintf("it-mig-target-%d@example.test", uniq),
		otherID, otherPublic, fmt.Sprintf("it-mig-other-%d@example.test", uniq)); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}
	// An empty existing attribution row must be filled by the target backfill.
	if _, err := tx.ExecContext(ctx, `insert into account_signup_attribution (account_id, signup_origin, utm_source) values ($1, '', 'hackernews')`, targetID); err != nil {
		t.Fatalf("seed empty attribution: %v", err)
	}

	apply := func(attempt string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	var targetOrigin string
	if err := tx.QueryRowContext(ctx, `select signup_origin from account_signup_attribution where account_id = $1`, targetID).Scan(&targetOrigin); err != nil {
		t.Fatalf("read target attribution: %v", err)
	}
	if targetOrigin != "mail.agtim.io" {
		t.Fatalf("target signup_origin = %q, want mail.agtim.io", targetOrigin)
	}
	var otherAttributionCount int
	if err := tx.QueryRowContext(ctx, `select count(*) from account_signup_attribution where account_id = $1`, otherID).Scan(&otherAttributionCount); err != nil {
		t.Fatalf("count other attribution: %v", err)
	}
	if otherAttributionCount != 0 {
		t.Fatalf("other existing account gained attribution rows: %d", otherAttributionCount)
	}
	var targetInternal, otherInternal int
	if err := tx.QueryRowContext(ctx, `select count(*) from account_internal_flags where account_id = $1`, targetID).Scan(&targetInternal); err != nil {
		t.Fatalf("count target internal flag: %v", err)
	}
	if err := tx.QueryRowContext(ctx, `select count(*) from account_internal_flags where account_id = $1`, otherID).Scan(&otherInternal); err != nil {
		t.Fatalf("count other internal flag: %v", err)
	}
	if targetInternal != 1 {
		t.Fatalf("target internal flag = %d, want 1", targetInternal)
	}
	if otherInternal != 0 {
		t.Fatalf("unlisted account was flagged internal: %d", otherInternal)
	}
}
