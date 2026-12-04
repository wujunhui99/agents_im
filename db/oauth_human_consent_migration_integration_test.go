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

// 037 迁移（MCP 人类授权）的真实 PG 验证：
//   - 可重复执行；
//   - oauth_authorization_codes / oauth_tokens / oauth_consents 都有
//     act_account_id 且可空（存量行没有代理人类）；
//   - oauth_tokens(act_account_id) 索引存在，便于按人类撤销其 Agent token。
//
// 需要已应用 001..036 的本地库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db/ -run HumanConsent -count=1
func TestOAuthHumanConsentMigrationAddsActAccountIdAgainstPostgres(t *testing.T) {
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

	content, err := os.ReadFile("migrations/037_oauth_human_consent.sql")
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
	apply("second")

	for _, table := range []string{"oauth_authorization_codes", "oauth_tokens", "oauth_consents"} {
		var dataType, nullable string
		if err := db.QueryRowContext(ctx, `
select data_type, is_nullable from information_schema.columns
where table_schema = 'public' and table_name = $1 and column_name = 'act_account_id'
`, table).Scan(&dataType, &nullable); err != nil {
			t.Fatalf("inspect %s.act_account_id: %v", table, err)
		}
		if dataType != "text" {
			t.Fatalf("%s.act_account_id type = %q, want text", table, dataType)
		}
		if nullable != "YES" {
			t.Fatalf("%s.act_account_id nullable = %q, want YES", table, nullable)
		}
	}

	var index int
	if err := db.QueryRowContext(ctx, `
select count(*) from pg_indexes
where schemaname = 'public' and tablename = 'oauth_tokens' and indexname = 'oauth_tokens_act_account_idx'
`).Scan(&index); err != nil {
		t.Fatalf("inspect act index: %v", err)
	}
	if index != 1 {
		t.Fatal("oauth_tokens_act_account_idx is missing")
	}

	// The columns must accept an act id and leave legacy rows NULL.
	uniq := time.Now().UnixNano()
	clientID := fmt.Sprintf("mcp_it_human_consent_%d", uniq)
	accountID := fmt.Sprintf("it_hc_account_%d", uniq)
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)
`, accountID, fmt.Sprintf("it-hc-%d@example.test", uniq),
		fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from oauth_tokens where token_hash = $1`, fmt.Sprintf("it-human-consent-%d", uniq))
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, source)
values ($1, 'IT human consent', '["http://127.0.0.1:1455/callback"]'::jsonb,
        '["authorization_code"]'::jsonb, 'mcp:message.read', 'none', 'dcr')
`, clientID); err != nil {
		t.Fatalf("insert client: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from oauth_clients where client_id = $1`, clientID)
	})
	var nullableAct sql.NullString
	if err := db.QueryRowContext(ctx, `
insert into oauth_tokens (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, 'access', $2, $3, 'mcp:message.read', 'https://mcp.example', now() + interval '1 hour')
on conflict (token_hash) do update set token_hash = excluded.token_hash
returning act_account_id
`, fmt.Sprintf("it-human-consent-%d", uniq), accountID, clientID).Scan(&nullableAct); err != nil {
		t.Fatalf("insert legacy-shaped token: %v", err)
	}
	if nullableAct.Valid {
		t.Fatalf("legacy token act_account_id = %q, want NULL", nullableAct.String)
	}
}
