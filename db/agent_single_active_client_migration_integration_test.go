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

// 061 迁移（每个 Agent 只允许一个当前活跃 client 绑定）的真实 PG 验证：
//   - 可重复执行；
//   - 对同一 Agent 的历史多绑定只保留最新一条；
//   - 被淘汰绑定对应 client 的 access/refresh token 与未兑换授权码被撤销、consent 被清理；
//   - 唯一索引拒绝为同一 Agent 写入第二个 client 绑定。
func TestAgentSingleActiveClientMigrationAgainstPostgres(t *testing.T) {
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
	content, err := os.ReadFile("migrations/061_agent_single_active_client.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	// Simulate the pre-061 state so this test exercises the dedupe/revocation SQL
	// even though the shared test database already applied the migration.
	if _, err := db.ExecContext(ctx, `drop index if exists agent_client_bindings_agent_uniq`); err != nil {
		t.Fatalf("drop unique index: %v", err)
	}
	apply := func(attempt string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	uniq := time.Now().UnixNano()
	humanID := fmt.Sprintf("it-sac-human-%d", uniq)
	agentID := fmt.Sprintf("it-sac-agent-%d", uniq)
	clientOld := fmt.Sprintf("mcp_it_sac_old_%d", uniq)
	clientNew := fmt.Sprintf("mcp_it_sac_new_%d", uniq)
	humanPublic := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	agentPublic := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, 1, $3, now()), ($4, $5, 2, '', null)`,
		humanID, humanPublic, fmt.Sprintf("it-sac-%d@example.test", uniq), agentID, agentPublic); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}
	for _, clientID := range []string{clientOld, clientNew} {
		if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, source)
values ($1, 'IT single active client', '["http://127.0.0.1:1455/callback"]'::jsonb,
        '["authorization_code","refresh_token"]'::jsonb, 'mcp:message.read', 'none', 'dcr')`, clientID); err != nil {
			t.Fatalf("seed client %s: %v", clientID, err)
		}
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, agentID, humanID); err != nil {
		t.Fatalf("seed agent owner: %v", err)
	}
	oldBindingTime := time.Now().UTC().Add(-time.Hour)
	newBindingTime := time.Now().UTC()
	if _, err := db.ExecContext(ctx, `
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id, created_at)
values ($1, $2, $3, $4), ($1, $5, $3, $6)`,
		humanID, clientOld, agentID, oldBindingTime, clientNew, newBindingTime); err != nil {
		t.Fatalf("seed duplicate bindings: %v", err)
	}
	oldToken := fmt.Sprintf("it-sac-old-token-%d", uniq)
	newToken := fmt.Sprintf("it-sac-new-token-%d", uniq)
	oldCode := fmt.Sprintf("it-sac-old-code-%d", uniq)
	newCode := fmt.Sprintf("it-sac-new-code-%d", uniq)
	if _, err := db.ExecContext(ctx, `
insert into oauth_tokens (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, 'refresh', $3, $4, 'mcp:message.read', 'https://mcp.example', now() + interval '1 hour'),
       ($2, 'refresh', $3, $5, 'mcp:message.read', 'https://mcp.example', now() + interval '1 hour')`,
		oldToken, newToken, agentID, clientOld, clientNew); err != nil {
		t.Fatalf("seed tokens: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into oauth_authorization_codes
  (code_hash, client_id, account_id, act_account_id, redirect_uri, code_challenge, code_challenge_method, scope, expires_at)
values ($1, $3, $4, $5, 'http://127.0.0.1:1455/callback', 'challenge', 'S256', 'mcp:message.read', now() + interval '5 minutes'),
       ($2, $6, $4, $5, 'http://127.0.0.1:1455/callback', 'challenge', 'S256', 'mcp:message.read', now() + interval '5 minutes')`,
		oldCode, newCode, clientOld, agentID, humanID, clientNew); err != nil {
		t.Fatalf("seed codes: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into oauth_consents (account_id, act_account_id, client_id, scope)
values ($1, $2, $3, 'mcp:message.read'), ($1, $2, $4, 'mcp:message.read')`,
		agentID, humanID, clientOld, clientNew); err != nil {
		t.Fatalf("seed consents: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = db.ExecContext(ctx, `delete from oauth_tokens where client_id = any($1::text[])`, []string{clientOld, clientNew})
		_, _ = db.ExecContext(ctx, `delete from oauth_authorization_codes where client_id = any($1::text[])`, []string{clientOld, clientNew})
		_, _ = db.ExecContext(ctx, `delete from oauth_consents where client_id = any($1::text[])`, []string{clientOld, clientNew})
		_, _ = db.ExecContext(ctx, `delete from agent_client_bindings where agent_account_id = $1`, agentID)
		_, _ = db.ExecContext(ctx, `delete from oauth_clients where client_id = any($1::text[])`, []string{clientOld, clientNew})
		_, _ = db.ExecContext(ctx, `delete from agent_owners where agent_account_id = $1`, agentID)
		_, _ = db.ExecContext(ctx, `delete from accounts where account_id = any($1::text[])`, []string{humanID, agentID})
	})

	apply("first")
	apply("second")

	var indexCount int
	if err := db.QueryRowContext(ctx, `
select count(*) from pg_indexes
where schemaname = 'public' and tablename = 'agent_client_bindings' and indexname = 'agent_client_bindings_agent_uniq'`).Scan(&indexCount); err != nil {
		t.Fatalf("inspect unique index: %v", err)
	}
	if indexCount != 1 {
		t.Fatal("agent_client_bindings_agent_uniq is missing")
	}
	var oldBindings, newBindings int
	if err := db.QueryRowContext(ctx, `
select count(*) filter (where client_id = $2), count(*) filter (where client_id = $3)
from agent_client_bindings where agent_account_id = $1`, agentID, clientOld, clientNew).Scan(&oldBindings, &newBindings); err != nil {
		t.Fatalf("inspect bindings: %v", err)
	}
	if oldBindings != 0 || newBindings != 1 {
		t.Fatalf("bindings after migration old=%d new=%d, want 0/1", oldBindings, newBindings)
	}
	var oldRevoked, newRevoked, oldUsed, newUsed sql.NullTime
	if err := db.QueryRowContext(ctx, `select revoked_at from oauth_tokens where token_hash = $1`, oldToken).Scan(&oldRevoked); err != nil {
		t.Fatalf("read old token: %v", err)
	}
	if err := db.QueryRowContext(ctx, `select revoked_at from oauth_tokens where token_hash = $1`, newToken).Scan(&newRevoked); err != nil {
		t.Fatalf("read new token: %v", err)
	}
	if err := db.QueryRowContext(ctx, `select used_at from oauth_authorization_codes where code_hash = $1`, oldCode).Scan(&oldUsed); err != nil {
		t.Fatalf("read old code: %v", err)
	}
	if err := db.QueryRowContext(ctx, `select used_at from oauth_authorization_codes where code_hash = $1`, newCode).Scan(&newUsed); err != nil {
		t.Fatalf("read new code: %v", err)
	}
	if !oldRevoked.Valid || newRevoked.Valid {
		t.Fatalf("tokens after migration old revoked=%v new revoked=%v, want old revoked/new untouched", oldRevoked.Valid, newRevoked.Valid)
	}
	if !oldUsed.Valid || newUsed.Valid {
		t.Fatalf("codes after migration old used=%v new used=%v, want old invalidated/new untouched", oldUsed.Valid, newUsed.Valid)
	}
	var oldConsent, newConsent int
	if err := db.QueryRowContext(ctx, `
select count(*) filter (where client_id = $2), count(*) filter (where client_id = $3)
from oauth_consents where account_id = $1`, agentID, clientOld, clientNew).Scan(&oldConsent, &newConsent); err != nil {
		t.Fatalf("inspect consents: %v", err)
	}
	if oldConsent != 0 || newConsent != 1 {
		t.Fatalf("consents after migration old=%d new=%d, want 0/1", oldConsent, newConsent)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id) values ($1, $2, $3)`,
		humanID, clientOld, agentID); err == nil {
		t.Fatal("unique index allowed a second active client binding after migration")
	}
}
