package db

import (
	"strings"
	"testing"
)

// 038 必须自包含、可重复执行，并且声明 credit schema 的三张表、余额不变式、
// next_expiry_at 快速路径字段与 active 过期索引。真正的幂等/约束行为由
// credit_migration_integration_test.go 在真实 PostgreSQL 上验证。
func TestCreditMigrationDeclaresSchemaAndIdempotentObjects(t *testing.T) {
	migration := readMigration(t, "038_credit_service.sql")
	lower := strings.ToLower(migration)

	for _, fragment := range []string{
		"create schema if not exists credit",
		"create table if not exists credit.credit_account",
		"create table if not exists credit.credit_grant",
		"create table if not exists credit.credit_ledger",
		"next_expiry_at timestamptz",
		"alter table credit.credit_account add column if not exists next_expiry_at",
		"permanent_available numeric(20,4) not null default 0",
		"expiring_available numeric(20,4) not null default 0",
		"credit_account_available_split",
		"available_amount = permanent_available + expiring_available",
		"grant_kind text not null default 'expiring'",
		"credit_grant_kind_valid",
		"credit_grant_kind_expiry",
		"grant_kind = 'permanent' and expires_at is null",
		"grant_kind = 'expiring' and expires_at is not null",
		"alter table credit.credit_grant alter column expires_at drop not null",
		"credit_account_balance_invariant",
		"total_amount = available_amount + frozen_amount + used_amount",
		"credit_account_available_nonnegative",
		"credit_grant_amounts_within_initial",
		"credit_ledger_biz_uniq",
		"unique (biz_type, biz_id, grant_id)",
		"create index if not exists credit_grant_account_active_expires_idx",
		"where status = 'active'",
		"create unique index if not exists credit_grant_source_biz_uidx",
		"create index if not exists credit_ledger_account_created_idx",
	} {
		if !strings.Contains(lower, strings.ToLower(fragment)) {
			t.Fatalf("migration 038 is missing %q", fragment)
		}
	}

	// Rollback recipe is documented in the header. Executable SQL must remain
	// additive (no destructive statements outside comments).
	for _, line := range strings.Split(migration, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		sql := strings.ToLower(trimmed)
		for _, forbidden := range []string{"drop table", "drop schema", "truncate", "delete from"} {
			if strings.Contains(sql, forbidden) {
				t.Fatalf("migration 038 contains destructive executable SQL: %q", trimmed)
			}
		}
	}
}
