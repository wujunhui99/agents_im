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

func migration032SQL(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file path")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "../../../../../.."))
	raw, err := os.ReadFile(filepath.Join(root, "db/migrations/032_agent_identity.sql"))
	if err != nil {
		t.Fatalf("read migration 032: %v", err)
	}
	return string(raw)
}

// countSameEmailHumanAgentPairs reports human+agent accounts sharing an email.
// They are legal after migration 032 and make the pre-032 global unique index
// impossible to rebuild.
func countSameEmailHumanAgentPairs(t *testing.T, ctx context.Context, tx *sql.Tx) int {
	t.Helper()
	var pairs int
	if err := tx.QueryRowContext(ctx, `
select count(*) from (
  select email_normalized
  from accounts
  where coalesce(email_normalized, '') <> ''
  group by email_normalized
  having count(*) > 1
) duplicates`).Scan(&pairs); err != nil {
		t.Fatalf("count same-email pairs: %v", err)
	}
	return pairs
}

func TestMigration030IsIdempotentAndEnforcesEmailUniqueness(t *testing.T) {
	ctx := context.Background()
	db := integrationDB(t)
	migration := migration030SQL(t)
	migration032 := migration032SQL(t)

	// 整个测试在一条事务里执行并回滚：DDL 在 PostgreSQL 中可事务化，这样
	// 并行运行的其它集成测试看不到全局索引被临时重建/删除，也不会污染共享库。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 030 重建的是「全局邮箱唯一」索引，而 032 之后同一邮箱合法地允许
	// 1 human + 1 agent 并存。共享集成库里如果已经有这种配对（本功能与
	// oauth 集成测试都会创建），全局索引必然建不起来；这是数据模型演进后的
	// 预期状态，不是 030 SQL 的缺陷，因此跳过而不是误报失败。
	if pairs := countSameEmailHumanAgentPairs(t, ctx, tx); pairs > 0 {
		t.Skipf("database has %d legitimate same-email human+agent pair(s) (post-032); "+
			"migration 030's global email index cannot be rebuilt", pairs)
	}

	// 连续执行两次：所有 DDL / 回填都必须可重复执行。
	for i := 0; i < 2; i++ {
		if _, err := tx.ExecContext(ctx, migration); err != nil {
			if strings.Contains(err.Error(), "23505") && strings.Contains(err.Error(), "accounts_email_normalized_uniq") {
				t.Skipf("concurrent post-032 same-email pair appeared while rebuilding the global email index: %v", err)
			}
			t.Fatalf("apply migration 030 (run %d): %v", i+1, err)
		}
	}

	var nullable string
	if err := tx.QueryRowContext(ctx, `select is_nullable from information_schema.columns
where table_schema = 'public' and table_name = 'accounts' and column_name = 'identifier'`).Scan(&nullable); err != nil {
		t.Fatalf("read identifier nullability: %v", err)
	}
	if nullable != "YES" {
		t.Fatalf("accounts.identifier is_nullable = %q, want YES", nullable)
	}

	var identifierConstraint int
	if err := tx.QueryRowContext(ctx, `select count(*) from pg_constraint
where conname = 'accounts_identifier_uniq' and conrelid = 'accounts'::regclass`).Scan(&identifierConstraint); err != nil {
		t.Fatalf("read identifier constraint: %v", err)
	}
	if identifierConstraint != 0 {
		t.Fatalf("accounts_identifier_uniq still present (%d)", identifierConstraint)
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
	agentID := prefix + "_agent"
	t.Cleanup(func() {
		for _, account := range accounts {
			_, _ = tx.ExecContext(context.Background(), `delete from accounts where account_id = $1`, account.id)
		}
		_, _ = tx.ExecContext(context.Background(), `delete from accounts where account_id = $1`, agentID)
		_, _ = tx.ExecContext(context.Background(), `delete from accounts where identifier like $1`, prefix+"%")
	})

	for _, account := range accounts {
		if _, err := tx.ExecContext(ctx,
			`insert into accounts (account_id, identifier, email_normalized) values ($1, $2, $3)`,
			account.id, account.identifier, account.email); err != nil {
			t.Fatalf("insert account %s: %v", account.id, err)
		}
	}

	// 030 的全局唯一索引仍然生效：同一规范化邮箱必须被拒绝。
	// 用 savepoint 隔离预期失败，避免整条测试事务被 PostgreSQL 中止。
	if _, err := tx.ExecContext(ctx, `savepoint duplicate_email`); err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	if _, err := tx.ExecContext(ctx,
		`insert into accounts (account_id, identifier, email_normalized) values ($1, null, $2)`,
		prefix+"_dup", emailA); err == nil {
		t.Fatal("duplicate email_normalized should violate accounts_email_normalized_uniq")
	} else if !strings.Contains(err.Error(), "23505") && !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		t.Fatalf("duplicate email error = %v, want unique violation", err)
	}
	if _, err := tx.ExecContext(ctx, `rollback to savepoint duplicate_email`); err != nil {
		t.Fatalf("rollback to savepoint: %v", err)
	}

	// 回填幂等：无邮箱的老账号重跑迁移后得到 <identifier>@test.local。
	legacyID := prefix + "_legacy"
	legacyIdentifier := prefix + "_legacy"
	if _, err := tx.ExecContext(ctx,
		`insert into accounts (account_id, identifier, email_normalized) values ($1, $2, '')`,
		legacyID, legacyIdentifier); err != nil {
		t.Fatalf("insert legacy account: %v", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		t.Fatalf("re-apply migration for backfill: %v", err)
	}
	var backfilled string
	if err := tx.QueryRowContext(ctx, `select email_normalized from accounts where account_id = $1`, legacyID).Scan(&backfilled); err != nil {
		t.Fatalf("read backfilled email: %v", err)
	}
	if want := legacyIdentifier + "@test.local"; backfilled != want {
		t.Fatalf("backfilled email = %q, want %q", backfilled, want)
	}

	// 032 接管唯一性：删除全局索引，改为 human/agent 分类内唯一；可重复执行。
	for i := 0; i < 2; i++ {
		if _, err := tx.ExecContext(ctx, migration032); err != nil {
			t.Fatalf("apply migration 032 (run %d): %v", i+1, err)
		}
	}
	var newIndex int
	if err := tx.QueryRowContext(ctx, `select count(*) from pg_indexes
where schemaname = 'public' and tablename = 'accounts' and indexname = 'accounts_account_type_email_uniq'`).Scan(&newIndex); err != nil {
		t.Fatalf("read new email index: %v", err)
	}
	if newIndex != 1 {
		t.Fatal("accounts_account_type_email_uniq missing after 032")
	}
	var oldIndex int
	if err := tx.QueryRowContext(ctx, `select count(*) from pg_indexes
where schemaname = 'public' and tablename = 'accounts' and indexname = 'accounts_email_normalized_uniq'`).Scan(&oldIndex); err != nil {
		t.Fatalf("read old email index: %v", err)
	}
	if oldIndex != 0 {
		t.Fatal("accounts_email_normalized_uniq should be removed by 032")
	}

	// 同一邮箱的 Agent 与 human 可以并存；第二个同类账号仍被拒绝。
	if _, err := tx.ExecContext(ctx,
		`insert into accounts (account_id, account_type, email_normalized) values ($1, 2, $2)`,
		agentID, emailA); err != nil {
		t.Fatalf("insert agent with human email: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `savepoint duplicate_agent`); err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	if _, err := tx.ExecContext(ctx,
		`insert into accounts (account_id, account_type, email_normalized) values ($1, 2, $2)`,
		prefix+"_agent_dup", emailA); err == nil {
		t.Fatal("second agent with the same email should violate the per-kind unique index")
	}
	if _, err := tx.ExecContext(ctx, `rollback to savepoint duplicate_agent`); err != nil {
		t.Fatalf("rollback to savepoint: %v", err)
	}
}
