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

// 034 迁移（MCP OAuth + 审计表）的真实 PG 验证：
//   - 迁移文件可重复执行（create ... if not exists + 回填 on conflict do nothing）；
//   - 已有 agent_credentials 会被回填成 client_credentials 的 oauth_clients；
//   - 没有 mcp_sessions（MCP 2026-07-28 无状态）；
//   - token/code 只有 hash 列，没有明文列。
//
// 需要已应用 001..032 的本地库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db/ -run MCPOAuth -count=1
func TestMCPOAuthMigrationIsIdempotentAndBackfillsClients(t *testing.T) {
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

	content, err := os.ReadFile("migrations/034_mcp_oauth.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	apply := func(attempt string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-oauth-mig-%d", uniq)
	clientID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-oauth-mig-%d@example.test", uniq)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed agent account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_credentials (client_id, account_id, secret_hash, scopes)
values ($1, $2, 'bcrypt-placeholder', 'mcp:message.read mcp:message.write')`, clientID, accountID); err != nil {
		t.Fatalf("seed agent credential: %v", err)
	}

	// 重复执行：第一次已建表，第二次必须只做幂等回填。
	apply("backfill")
	apply("backfill rerun")

	var scopes string
	var grantTypes string
	if err := db.QueryRowContext(ctx, `
select scopes, grant_types::text from oauth_clients where client_id = $1`, clientID).
		Scan(&scopes, &grantTypes); err != nil {
		t.Fatalf("backfilled oauth client missing: %v", err)
	}
	if scopes != "mcp:message.read mcp:message.write" {
		t.Fatalf("backfilled scopes = %q", scopes)
	}
	if grantTypes != `["client_credentials"]` {
		t.Fatalf("backfilled grant_types = %q, want client_credentials only", grantTypes)
	}

	var sessions int
	if err := db.QueryRowContext(ctx, `select count(*) from information_schema.tables
where table_schema = 'public' and table_name = 'mcp_sessions'`).Scan(&sessions); err != nil {
		t.Fatalf("look up mcp_sessions: %v", err)
	}
	if sessions != 0 {
		t.Fatal("migration 034 must not create mcp_sessions (stateless MCP)")
	}

	for _, table := range []string{"oauth_tokens", "oauth_authorization_codes"} {
		var plaintextColumns int
		if err := db.QueryRowContext(ctx, `
select count(*) from information_schema.columns
where table_schema = 'public' and table_name = $1 and column_name in ('access_token','refresh_token','code')`,
			table).Scan(&plaintextColumns); err != nil {
			t.Fatalf("inspect %s: %v", table, err)
		}
		if plaintextColumns != 0 {
			t.Fatalf("%s must not store plaintext tokens/codes", table)
		}
	}
}
