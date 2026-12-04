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

// TestOAuthAgentClientBackfillMigrationIsIdempotent exercises migration 039 on a
// real Postgres:
//   - missing rows for active agent_credentials are created from
//     agent_credentials + accounts + profiles;
//   - the backfill is idempotent (a second apply creates nothing);
//   - an existing DCR client with the same client_id is never overwritten;
//   - revoked credentials are not backfilled (matching 034's active semantics).
//
// Requires a migrated local database (001..038):
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./db/ -run OAuthAgentClientBackfill -count=1
func TestOAuthAgentClientBackfillMigrationIsIdempotent(t *testing.T) {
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

	content, err := os.ReadFile("migrations/039_oauth_agent_client_backfill.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	apply := func(attempt string) {
		t.Helper()
		if _, err := db.ExecContext(context.Background(), string(content)); err != nil {
			t.Fatalf("apply migration (%s): %v", attempt, err)
		}
	}
	apply("first")

	uniq := time.Now().UnixNano()
	agentAccountID := fmt.Sprintf("it-ocb-agent-%d", uniq)
	agentClientID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	agentEmail := fmt.Sprintf("it-ocb-agent-%d@example.test", uniq)
	dcrAccountID := fmt.Sprintf("it-ocb-dcr-%d", uniq)
	dcrClientID := fmt.Sprintf("agt_%022d", (uniq+1)%1_000_000_000_000_000_000)
	dcrEmail := fmt.Sprintf("it-ocb-dcr-%d@example.test", uniq)
	revokedAccountID := fmt.Sprintf("it-ocb-revoked-%d", uniq)
	revokedClientID := fmt.Sprintf("agt_%022d", (uniq+2)%1_000_000_000_000_000_000)
	revokedEmail := fmt.Sprintf("it-ocb-revoked-%d@example.test", uniq)
	t.Cleanup(func() {
		for _, accountID := range []string{agentAccountID, dcrAccountID, revokedAccountID} {
			_, _ = db.ExecContext(context.Background(), `delete from profiles where account_id = $1`, accountID)
			_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
		}
		for _, clientID := range []string{agentClientID, dcrClientID, revokedClientID} {
			_, _ = db.ExecContext(context.Background(), `delete from oauth_clients where client_id = $1`, clientID)
		}
	})

	seed := func(accountID, clientID, email, displayName string, revoked bool) {
		t.Helper()
		ctx := context.Background()
		if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
			t.Fatalf("seed account %s: %v", accountID, err)
		}
		if _, err := db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $2)`,
			accountID, displayName); err != nil {
			t.Fatalf("seed profile %s: %v", accountID, err)
		}
		var revokedAt sql.NullTime
		if revoked {
			revokedAt = sql.NullTime{Time: time.Now(), Valid: true}
		}
		if _, err := db.ExecContext(ctx, `
insert into agent_credentials (client_id, account_id, secret_hash, scopes, revoked_at)
values ($1, $2, 'bcrypt-placeholder', 'mcp:message.read mcp:message.write', $3)`,
			clientID, accountID, revokedAt); err != nil {
			t.Fatalf("seed agent credential %s: %v", clientID, err)
		}
	}
	seed(agentAccountID, agentClientID, agentEmail, "Backfill Agent", false)
	seed(dcrAccountID, dcrClientID, dcrEmail, "DCR Agent", false)
	seed(revokedAccountID, revokedClientID, revokedEmail, "Revoked Agent", true)

	// A DCR client with the same client_id as an agent credential must survive.
	if _, err := db.ExecContext(context.Background(), `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, source)
values ($1, null, 'Existing DCR', '["https://dcr.example/cb"]'::jsonb,
        '["authorization_code"]'::jsonb, 'dcr:scope', 'none', 'dcr-secret-hash', 'dcr')`,
		dcrClientID); err != nil {
		t.Fatalf("seed dcr client: %v", err)
	}

	apply("backfill")
	apply("backfill rerun")

	var clientName, source, authMethod, scopes, grants string
	if err := db.QueryRowContext(context.Background(), `
select client_name, source, token_endpoint_auth_method, scopes, grant_types::text
from oauth_clients where client_id = $1`, agentClientID).
		Scan(&clientName, &source, &authMethod, &scopes, &grants); err != nil {
		t.Fatalf("backfilled agent client missing: %v", err)
	}
	if clientName != "Backfill Agent" || source != "agent" || authMethod != "client_secret_post" {
		t.Fatalf("backfilled client = name:%q source:%q auth:%q", clientName, source, authMethod)
	}
	if scopes != "mcp:message.read mcp:message.write" || grants != `["client_credentials"]` {
		t.Fatalf("backfilled scopes/grants = %q/%q", scopes, grants)
	}

	var agentRows int
	if err := db.QueryRowContext(context.Background(), `
select count(*) from oauth_clients where client_id = $1`, agentClientID).Scan(&agentRows); err != nil {
		t.Fatalf("count backfilled rows: %v", err)
	}
	if agentRows != 1 {
		t.Fatalf("backfilled rows = %d, want exactly 1 after two applies", agentRows)
	}

	var dcrSource, dcrScopes, dcrSecret string
	if err := db.QueryRowContext(context.Background(), `
select source, scopes, coalesce(client_secret_hash, '') from oauth_clients where client_id = $1`, dcrClientID).
		Scan(&dcrSource, &dcrScopes, &dcrSecret); err != nil {
		t.Fatalf("existing dcr client missing: %v", err)
	}
	if dcrSource != "dcr" || dcrScopes != "dcr:scope" || dcrSecret != "dcr-secret-hash" {
		t.Fatalf("migration overwrote DCR client: source=%q scopes=%q secret=%q", dcrSource, dcrScopes, dcrSecret)
	}

	var revokedRows int
	if err := db.QueryRowContext(context.Background(), `
select count(*) from oauth_clients where client_id = $1`, revokedClientID).Scan(&revokedRows); err != nil {
		t.Fatalf("count revoked rows: %v", err)
	}
	if revokedRows != 0 {
		t.Fatalf("revoked credential was backfilled (%d rows), want 0", revokedRows)
	}
}
