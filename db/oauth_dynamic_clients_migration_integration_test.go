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

// 035 迁移（DCR + CIMD 客户端）的真实 PG 验证：
//   - 可重复执行；
//   - oauth_clients.client_id 不再外键到 agent_credentials，account_id 可空；
//   - DCR / CIMD 客户端可以无 account 落库，auth method 允许 none；
//   - source 默认/约束正确，重复执行不会改写 dcr/cimd 行。
//
// 需要已应用 001..034 的本地库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db/ -run OAuthDynamic -count=1
func TestOAuthDynamicClientsMigrationSupportsDCRAndCIMDAgainstPostgres(t *testing.T) {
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

	content, err := os.ReadFile("migrations/035_oauth_dynamic_clients.sql")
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

	// account_id 必须可空（DCR/CIMD 注册时还没有 Agent）。
	var nullable string
	if err := db.QueryRowContext(ctx, `
select is_nullable from information_schema.columns
where table_schema = 'public' and table_name = 'oauth_clients' and column_name = 'account_id'
`).Scan(&nullable); err != nil {
		t.Fatalf("inspect account_id: %v", err)
	}
	if nullable != "YES" {
		t.Fatalf("oauth_clients.account_id nullable = %q, want YES", nullable)
	}

	for _, column := range []string{
		"client_secret_hash", "client_uri", "logo_uri", "software_id",
		"registration_access_token_hash", "source",
	} {
		var dataType, columnDefault string
		if err := db.QueryRowContext(ctx, `
select data_type, coalesce(column_default, '') from information_schema.columns
where table_schema = 'public' and table_name = 'oauth_clients' and column_name = $1
`, column).Scan(&dataType, &columnDefault); err != nil {
			t.Fatalf("inspect oauth_clients.%s: %v", column, err)
		}
		if dataType != "text" {
			t.Fatalf("oauth_clients.%s type = %q, want text", column, dataType)
		}
		if column == "source" && columnDefault != "'agent'::text" {
			t.Fatalf("oauth_clients.source default = %q, want 'agent'", columnDefault)
		}
	}

	// client_id 上不得再有任何指向 agent_credentials 的外键。
	var agentForeignKey int
	if err := db.QueryRowContext(ctx, `
select count(*)
from pg_constraint c
join pg_class source on source.oid = c.conrelid
join pg_class target on target.oid = c.confrelid
where c.contype = 'f'
  and source.relname = 'oauth_clients'
  and target.relname = 'agent_credentials'
`).Scan(&agentForeignKey); err != nil {
		t.Fatalf("inspect oauth_clients foreign keys: %v", err)
	}
	if agentForeignKey != 0 {
		t.Fatalf("oauth_clients still has %d foreign key(s) to agent_credentials", agentForeignKey)
	}

	uniq := time.Now().UnixNano()
	dcrID := fmt.Sprintf("mcp_it_dcr_%d", uniq)
	cimdID := fmt.Sprintf("https://client-%d.example.test/client.json", uniq)
	defaultID := fmt.Sprintf("mcp_it_default_%d", uniq)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(),
			`delete from oauth_clients where client_id in ($1, $2, $3)`, dcrID, cimdID, defaultID)
	})

	// DCR public client: no account, auth method none.
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, source)
values ($1, 'IT DCR', '["http://127.0.0.1:1455/callback"]'::jsonb,
        '["authorization_code","refresh_token"]'::jsonb, 'mcp:message.read', 'none', 'dcr')`,
		dcrID); err != nil {
		t.Fatalf("insert DCR client: %v", err)
	}

	// CIMD client: client_id is an HTTPS URL, still no account.
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, source)
values ($1, 'IT CIMD', '["http://127.0.0.1:1455/callback"]'::jsonb,
        '["authorization_code"]'::jsonb, 'mcp:message.read', 'none', 'cimd')`,
		cimdID); err != nil {
		t.Fatalf("insert CIMD client: %v", err)
	}

	// A row inserted without source gets the 'agent' default, matching the
	// backfill of pre-035 Agent rows.
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, client_name, redirect_uris, grant_types, scopes)
values ($1, 'IT default', '[]'::jsonb, '["client_credentials"]'::jsonb, 'mcp:message.read')`,
		defaultID); err != nil {
		t.Fatalf("insert default-source client: %v", err)
	}

	var dcrAccount sql.NullString
	var dcrSource, dcrAuth string
	if err := db.QueryRowContext(ctx, `
select account_id, source, token_endpoint_auth_method from oauth_clients where client_id = $1`, dcrID).
		Scan(&dcrAccount, &dcrSource, &dcrAuth); err != nil {
		t.Fatalf("read DCR client: %v", err)
	}
	if dcrAccount.Valid || dcrSource != "dcr" || dcrAuth != "none" {
		t.Fatalf("DCR client = account=%v source=%q auth=%q", dcrAccount, dcrSource, dcrAuth)
	}
	var cimdAccount sql.NullString
	if err := db.QueryRowContext(ctx, `
select account_id from oauth_clients where client_id = $1`, cimdID).Scan(&cimdAccount); err != nil {
		t.Fatalf("read CIMD client: %v", err)
	}
	if cimdAccount.Valid {
		t.Fatalf("CIMD client account_id = %v, want NULL", cimdAccount)
	}
	var defaultSource string
	if err := db.QueryRowContext(ctx, `
select source from oauth_clients where client_id = $1`, defaultID).Scan(&defaultSource); err != nil {
		t.Fatalf("read default-source client: %v", err)
	}
	if defaultSource != "agent" {
		t.Fatalf("default source = %q, want agent", defaultSource)
	}

	// source / auth method constraints still reject invalid values.
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, redirect_uris, grant_types, scopes, source)
values ($1, '[]'::jsonb, '[]'::jsonb, '', 'evil')`, dcrID+"-bad-source"); err == nil {
		t.Fatal("invalid source was accepted")
	}
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, redirect_uris, grant_types, scopes, token_endpoint_auth_method)
values ($1, '[]'::jsonb, '[]'::jsonb, '', 'private_key_jwt')`, dcrID+"-bad-auth"); err == nil {
		t.Fatal("invalid token_endpoint_auth_method was accepted")
	}

	// Re-running the migration must not rewrite existing dcr/cimd rows.
	apply("after inserts")
	var afterSource string
	if err := db.QueryRowContext(ctx, `
select source from oauth_clients where client_id = $1`, dcrID).Scan(&afterSource); err != nil {
		t.Fatalf("read DCR client after rerun: %v", err)
	}
	if afterSource != "dcr" {
		t.Fatalf("DCR source after migration rerun = %q", afterSource)
	}
}
