//go:build integration

package db

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// 038 在真实 PostgreSQL 上的幂等 / 约束 / next_expiry_at 回填验证。
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55434/agents_im?sslmode=disable \
//	  go test -tags integration ./db -run Credit -count=1
func TestCreditMigrationIsIdempotentAndEnforcesConstraints(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("AGENTS_IM_POSTGRES_DSN"))
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for migration integration tests")
	}
	content, err := os.ReadFile("migrations/038_credit_service.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)

	// Serialize with service/credit integration tests (separate package test
	// binary) so both writers do not deadlock on credit.* DDL/DML.
	const creditMigrationTestLock int64 = 7040380001
	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, creditMigrationTestLock); err != nil {
		t.Fatalf("acquire advisory lock: %v", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, creditMigrationTestLock)
	}()

	apply := func(attempt string) {
		t.Helper()
		if _, err := conn.Exec(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")
	apply("second")

	// --- schema / table / column shape ---
	for _, table := range []string{"credit_account", "credit_grant", "credit_ledger"} {
		var exists bool
		if err := conn.QueryRow(ctx, `
select exists (
  select 1 from information_schema.tables
  where table_schema = 'credit' and table_name = $1
)
`, table).Scan(&exists); err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("credit.%s is missing", table)
		}
	}
	var nextExpiryType string
	if err := conn.QueryRow(ctx, `
select data_type from information_schema.columns
where table_schema = 'credit' and table_name = 'credit_account' and column_name = 'next_expiry_at'
`).Scan(&nextExpiryType); err != nil {
		t.Fatalf("next_expiry_at column: %v", err)
	}
	if nextExpiryType != "timestamp with time zone" {
		t.Fatalf("next_expiry_at type = %q", nextExpiryType)
	}
	for _, column := range []string{"permanent_available", "expiring_available"} {
		var columnType string
		if err := conn.QueryRow(ctx, `
select data_type from information_schema.columns
where table_schema = 'credit' and table_name = 'credit_account' and column_name = $1
`, column).Scan(&columnType); err != nil {
			t.Fatalf("credit_account.%s column: %v", column, err)
		}
		if columnType != "numeric" {
			t.Fatalf("credit_account.%s type = %q", column, columnType)
		}
	}
	var grantKindDefault string
	var grantKindNullable string
	if err := conn.QueryRow(ctx, `
select column_default, is_nullable from information_schema.columns
where table_schema = 'credit' and table_name = 'credit_grant' and column_name = 'grant_kind'
`).Scan(&grantKindDefault, &grantKindNullable); err != nil {
		t.Fatalf("credit_grant.grant_kind column: %v", err)
	}
	if !strings.Contains(grantKindDefault, "expiring") || grantKindNullable != "NO" {
		t.Fatalf("grant_kind default/nullable = %q/%q", grantKindDefault, grantKindNullable)
	}
	var expiresAtNullable string
	if err := conn.QueryRow(ctx, `
select is_nullable from information_schema.columns
where table_schema = 'credit' and table_name = 'credit_grant' and column_name = 'expires_at'
`).Scan(&expiresAtNullable); err != nil {
		t.Fatalf("credit_grant.expires_at column: %v", err)
	}
	if expiresAtNullable != "YES" {
		t.Fatalf("expires_at is_nullable = %q, want YES", expiresAtNullable)
	}

	for _, indexName := range []string{
		"credit_grant_account_active_expires_idx",
		"credit_grant_account_expiring_idx",
		"credit_grant_source_biz_uidx",
		"credit_ledger_account_created_idx",
	} {
		var exists bool
		if err := conn.QueryRow(ctx, `
select exists (
  select 1 from pg_indexes where schemaname = 'credit' and indexname = $1
)
`, indexName).Scan(&exists); err != nil {
			t.Fatalf("check index %s: %v", indexName, err)
		}
		if !exists {
			t.Fatalf("credit index %s is missing", indexName)
		}
	}

	for _, constraintName := range []string{
		"credit_account_balance_invariant",
		"credit_account_available_nonnegative",
		"credit_grant_amounts_within_initial",
		"credit_grant_kind_valid",
		"credit_grant_kind_expiry",
		"credit_account_available_split",
		"credit_ledger_biz_uniq",
	} {
		var exists bool
		if err := conn.QueryRow(ctx, `
select exists (
  select 1 from pg_constraint where conname = $1
)
`, constraintName).Scan(&exists); err != nil {
			t.Fatalf("check constraint %s: %v", constraintName, err)
		}
		if !exists {
			t.Fatalf("credit constraint %s is missing", constraintName)
		}
	}

	ownerID, err := publicid.New(publicid.KindHum)
	if err != nil {
		t.Fatalf("mint owner id: %v", err)
	}
	accountID, err := publicid.New(publicid.KindCrd)
	if err != nil {
		t.Fatalf("mint account id: %v", err)
	}
	grantID, err := publicid.New(publicid.KindGrt)
	if err != nil {
		t.Fatalf("mint grant id: %v", err)
	}
	txID, err := publicid.New(publicid.KindCtx)
	if err != nil {
		t.Fatalf("mint tx id: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = conn.Exec(cleanupCtx, `delete from credit.credit_account where owner_id = $1`, ownerID)
	})

	if _, err := conn.Exec(ctx, `
insert into credit.credit_account (account_id, owner_type, owner_id, currency)
values ($1, 'user', $2, 'USD')
`, accountID, ownerID); err != nil {
		t.Fatalf("insert valid account: %v", err)
	}
	if _, err := conn.Exec(ctx, `
insert into credit.credit_grant
  (grant_id, account_id, source_type, initial_amount, available_amount, expires_at, status, reason)
values ($1, $2, 'admin_grant', 10, 10, now() + interval '7 days', 'active', 'migration test')
`, grantID, accountID); err != nil {
		t.Fatalf("insert valid grant: %v", err)
	}
	if _, err := conn.Exec(ctx, `
insert into credit.credit_ledger
  (tx_id, account_id, grant_id, biz_type, biz_id, direction, amount, balance_after, available_after)
values ($1, $2, $3, 'grant', 'k1', 1, 10, 10, 10)
`, txID, accountID, grantID); err != nil {
		t.Fatalf("insert valid ledger: %v", err)
	}

	expectFailure := func(name, sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err == nil {
			t.Fatalf("%s was accepted but must be rejected", name)
		}
	}
	expectFailure("balance invariant", `
insert into credit.credit_account
  (account_id, owner_type, owner_id, currency, total_amount, available_amount, frozen_amount, used_amount)
values ('crd_brokeninvariant000001', 'user', $1, 'EUR', 10, 5, 0, 0)
`, ownerID)
	expectFailure("negative available", `
insert into credit.credit_account
  (account_id, owner_type, owner_id, currency, total_amount, available_amount, frozen_amount, used_amount)
values ('crd_negativeavailable0001', 'user', $1, 'EUR', 0, -1, 0, 1)
`, ownerID)
	expectFailure("duplicate owner/currency", `
insert into credit.credit_account (account_id, owner_type, owner_id, currency)
values ('crd_duplicateowner0000001', 'user', $1, 'USD')
`, ownerID)
	expectFailure("grant amount exceeds initial", `
insert into credit.credit_grant
  (grant_id, account_id, source_type, initial_amount, available_amount, expires_at, status)
values ('grt_overgrant000000000001', $1, 'admin_grant', 5, 6, now() + interval '1 day', 'active')
`, accountID)
	expectFailure("duplicate ledger business key", `
insert into credit.credit_ledger
  (tx_id, account_id, grant_id, biz_type, biz_id, direction, amount, balance_after, available_after)
values ('ctx_duplicateledger00000001', $1, $2, 'grant', 'k1', 1, 10, 10, 10)
`, accountID, grantID)
	expectFailure("available split invariant", `
insert into credit.credit_account
  (account_id, owner_type, owner_id, currency, available_amount,
   permanent_available, expiring_available)
values ('crd_badsplit000000000001', 'user', $1, 'EUR', 10, 5, 4)
`, ownerID)
	expectFailure("permanent grant with expires_at", `
insert into credit.credit_grant
  (grant_id, account_id, source_type, grant_kind, initial_amount, available_amount, expires_at, status)
values ('grt_permanentexpiry000001', $1, 'admin_grant', 'permanent', 5, 5, now() + interval '1 day', 'active')
`, accountID)
	expectFailure("expiring grant without expires_at", `
insert into credit.credit_grant
  (grant_id, account_id, source_type, grant_kind, initial_amount, available_amount, expires_at, status)
values ('grt_expiringnoexpiry000001', $1, 'admin_grant', 'expiring', 5, 5, null, 'active')
`, accountID)

	// --- next_expiry_at backfill on re-run ---
	if _, err := conn.Exec(ctx, `update credit.credit_account set next_expiry_at = null where account_id = $1`, accountID); err != nil {
		t.Fatalf("clear next_expiry_at: %v", err)
	}
	apply("backfill")
	var nextExpiry time.Time
	var grantExpiry time.Time
	if err := conn.QueryRow(ctx, `
select a.next_expiry_at, g.expires_at
from credit.credit_account a
join credit.credit_grant g on g.account_id = a.account_id
where a.account_id = $1 and g.grant_id = $2
`, accountID, grantID).Scan(&nextExpiry, &grantExpiry); err != nil {
		t.Fatalf("read next_expiry_at backfill: %v", err)
	}
	if !nextExpiry.Equal(grantExpiry) {
		t.Fatalf("next_expiry_at = %s, want %s", nextExpiry, grantExpiry)
	}
}
