//go:build integration

package model_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// 本测试验证 #704 迁移 030 的在线/幂等语义与 email 唯一约束。需要已应用
// db/migrations 的本地 PG：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/identity/rpc/internal/user/model -run Email
func migration030SQL(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file path")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "../../../../../.."))
	raw, err := os.ReadFile(filepath.Join(root, "db/migrations/030_drop_account_identifier.sql"))
	if err != nil {
		t.Fatalf("read migration 030: %v", err)
	}
	return string(raw)
}

func integrationDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigration030IsIdempotentAndEnforcesEmailUniqueness(t *testing.T) {
	ctx := context.Background()
	db := integrationDB(t)
	migration := migration030SQL(t)

	// 连续执行两次：所有 DDL / 回填都必须可重复执行。
	for i := 0; i < 2; i++ {
		if _, err := db.ExecContext(ctx, migration); err != nil {
			t.Fatalf("apply migration 030 (run %d): %v", i+1, err)
		}
	}

	var nullable string
	if err := db.QueryRowContext(ctx, `select is_nullable from information_schema.columns
where table_schema = 'public' and table_name = 'accounts' and column_name = 'identifier'`).Scan(&nullable); err != nil {
		t.Fatalf("read identifier nullability: %v", err)
	}
	if nullable != "YES" {
		t.Fatalf("accounts.identifier is_nullable = %q, want YES", nullable)
	}

	var identifierConstraint int
	if err := db.QueryRowContext(ctx, `select count(*) from pg_constraint
where conname = 'accounts_identifier_uniq' and conrelid = 'accounts'::regclass`).Scan(&identifierConstraint); err != nil {
		t.Fatalf("read identifier constraint: %v", err)
	}
	if identifierConstraint != 0 {
		t.Fatalf("accounts_identifier_uniq still present (%d)", identifierConstraint)
	}

	var emailIndex int
	if err := db.QueryRowContext(ctx, `select count(*) from pg_indexes
where schemaname = 'public' and tablename = 'accounts' and indexname = 'accounts_email_normalized_uniq'`).Scan(&emailIndex); err != nil {
		t.Fatalf("read email index: %v", err)
	}
	if emailIndex != 1 {
		t.Fatalf("accounts_email_normalized_uniq missing")
	}

	base := time.Now().UnixNano() % 1_000_000_000
	prefix := fmt.Sprintf("it704_%d", base)
	emailA := prefix + "_a@test.local"
	emailB := prefix + "_b@test.local"
	accounts := []struct {
		id         string
		identifier any
		email      string
	}{
		{prefix + "_a", prefix + "_a", emailA},
		{prefix + "_b", nil, emailB}, // identifier 可空：新代码不再读写它。
	}
	t.Cleanup(func() {
		for _, account := range accounts {
			_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, account.id)
		}
		_, _ = db.ExecContext(context.Background(), `delete from accounts where identifier like $1`, prefix+"%")
	})

	for _, account := range accounts {
		if _, err := db.ExecContext(ctx,
			`insert into accounts (account_id, identifier, email_normalized) values ($1, $2, $3)`,
			account.id, account.identifier, account.email); err != nil {
			t.Fatalf("insert account %s: %v", account.id, err)
		}
	}

	// 同一规范化邮箱必须被唯一索引拒绝。
	if _, err := db.ExecContext(ctx,
		`insert into accounts (account_id, identifier, email_normalized) values ($1, null, $2)`,
		prefix+"_dup", emailA); err == nil {
		t.Fatal("duplicate email_normalized should violate accounts_email_normalized_uniq")
	} else if !strings.Contains(err.Error(), "23505") && !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		t.Fatalf("duplicate email error = %v, want unique violation", err)
	}

	// 回填幂等：无邮箱的老账号重跑迁移后得到 <identifier>@test.local。
	legacyID := prefix + "_legacy"
	legacyIdentifier := prefix + "_legacy"
	if _, err := db.ExecContext(ctx,
		`insert into accounts (account_id, identifier, email_normalized) values ($1, $2, '')`,
		legacyID, legacyIdentifier); err != nil {
		t.Fatalf("insert legacy account: %v", err)
	}
	if _, err := db.ExecContext(ctx, migration); err != nil {
		t.Fatalf("re-apply migration for backfill: %v", err)
	}
	var backfilled string
	if err := db.QueryRowContext(ctx, `select email_normalized from accounts where account_id = $1`, legacyID).Scan(&backfilled); err != nil {
		t.Fatalf("read backfilled email: %v", err)
	}
	if want := legacyIdentifier + "@test.local"; backfilled != want {
		t.Fatalf("backfilled email = %q, want %q", backfilled, want)
	}
}
