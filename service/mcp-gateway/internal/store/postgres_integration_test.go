//go:build integration

package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// TestPostgresAuditAndRevocation exercises the real mcp_tool_calls insert and the
// oauth_tokens revocation lookup against a migrated local database:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./service/mcp-gateway/internal/store -count=1
func TestPostgresAuditAndRevocation(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for MCP gateway integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-mcp-%d", uniq)
	ownerID := fmt.Sprintf("it-mcp-owner-%d", uniq)
	clientID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-mcp-%d@example.test", uniq)
	ownerEmail := fmt.Sprintf("it-mcp-owner-%d@example.test", uniq)
	tokenHash := fmt.Sprintf("it-mcp-token-%d", uniq)

	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from mcp_tool_calls where account_id = $1`, clientID)
		_, _ = db.ExecContext(context.Background(), `delete from agent_owners where agent_account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, ownerID)
	})
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 1, $2, now(), $3)`, ownerID, ownerEmail, fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)); err != nil {
		t.Fatalf("seed owner account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_credentials (client_id, account_id, secret_hash, scopes)
values ($1, $2, 'bcrypt-placeholder', 'mcp:message.write')`, clientID, accountID); err != nil {
		t.Fatalf("seed agent credential: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, account_id, grant_types, scopes)
values ($1, $2, '["client_credentials"]'::jsonb, 'mcp:message.write')`, clientID, accountID); err != nil {
		t.Fatalf("seed oauth client: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into oauth_tokens (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, 'access', $2, $3, 'mcp:message.write', 'https://mcp.example', now() + interval '1 hour')`,
		tokenHash, accountID, clientID); err != nil {
		t.Fatalf("seed access token: %v", err)
	}

	st, err := NewPostgres(dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	active, err := st.IsAccessTokenActive(ctx, tokenHash)
	if err != nil || !active {
		t.Fatalf("access token active = %v err=%v", active, err)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, accountID, ownerID); err != nil {
		t.Fatalf("seed agent owner: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
update agent_owners set suspended_at = now() where agent_account_id = $1`, accountID); err != nil {
		t.Fatalf("suspend agent: %v", err)
	}
	active, err = st.IsAccessTokenActive(ctx, tokenHash)
	if err != nil || active {
		t.Fatalf("suspended agent token active = %v err=%v", active, err)
	}
	if _, err := db.ExecContext(ctx, `
update agent_owners set suspended_at = null where agent_account_id = $1`, accountID); err != nil {
		t.Fatalf("unsuspend agent: %v", err)
	}
	active, err = st.IsAccessTokenActive(ctx, tokenHash)
	if err != nil || !active {
		t.Fatalf("unsuspended agent token active = %v err=%v", active, err)
	}
	if _, err := db.ExecContext(ctx, `update oauth_tokens set revoked_at = now() where token_hash = $1`, tokenHash); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	active, err = st.IsAccessTokenActive(ctx, tokenHash)
	if err != nil || active {
		t.Fatalf("revoked token active = %v err=%v", active, err)
	}

	record := ToolCallRecord{
		AccountID:  clientID,
		ClientID:   clientID,
		Tool:       "send_message",
		Scope:      "mcp:message.write",
		ArgsDigest: "abc123",
		Status:     StatusOK,
		DurationMS: 12,
		TraceID:    "trace-it",
	}
	if err := st.RecordToolCall(ctx, record); err != nil {
		t.Fatalf("record audit: %v", err)
	}
	var (
		status, digest, traceID, errorCode string
		duration                           int64
	)
	if err := db.QueryRowContext(ctx, `
select status, args_digest, duration_ms, trace_id, error_code
from mcp_tool_calls
where account_id = $1 and tool = 'send_message'
order by call_id desc limit 1`, clientID).Scan(&status, &digest, &duration, &traceID, &errorCode); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if status != StatusOK || digest != "abc123" || duration != 12 || traceID != "trace-it" || errorCode != "" {
		t.Fatalf("audit row = status=%q digest=%q duration=%d trace=%q error=%q", status, digest, duration, traceID, errorCode)
	}
}
