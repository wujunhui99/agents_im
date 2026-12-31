//go:build integration

package tests

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestAgentOwnershipMigrationBackfillIsIdempotent verifies migration 049 on a
// real PostgreSQL database: earliest human authorization wins across consents
// and authorization codes, ownerless agents stay ownerless, existing accounts
// and profiles are untouched, and re-running the migration changes nothing.
func TestAgentOwnershipMigrationBackfillIsIdempotent(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	lockConn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("open advisory lock conn: %v", err)
	}
	if _, err := lockConn.ExecContext(ctx, `select pg_advisory_lock(737001)`); err != nil {
		t.Fatalf("acquire ownership test lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = lockConn.ExecContext(context.Background(), `select pg_advisory_unlock(737001)`)
		_ = lockConn.Close()
	})
	migrationPaths := []string{"049_agent_ownership.sql", "050_agent_client_bindings.sql"}
	migrations := make([]string, 0, len(migrationPaths))
	for _, name := range migrationPaths {
		body, err := os.ReadFile(filepath.Join(repositoryRoot(t), "db", "migrations", name))
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		migrations = append(migrations, string(body))
	}

	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("itown-%d", uniq)
	insertAccount := func(suffix string, accountType int, email string) string {
		t.Helper()
		id := prefix + "-" + suffix
		prefix := "hum"
		if accountType == 2 {
			prefix = "agt"
		}
		if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, public_id)
values ($1, $2, $3, agents_im_public_id($4))`, id, accountType, email, prefix); err != nil {
			t.Fatalf("seed account %s: %v", suffix, err)
		}
		return id
	}
	insertProfile := func(accountID, displayName string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $2)`, accountID, displayName); err != nil {
			t.Fatalf("seed profile %s: %v", accountID, err)
		}
	}
	insertClientWith := func(suffix, accountID, source string) string {
		t.Helper()
		id := prefix + "-client-" + suffix
		if _, err := db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, source)
values ($1, nullif($2, ''), 'IT Client', '["https://client.example/cb"]'::jsonb, '["authorization_code"]'::jsonb, 'mcp:message.read', 'none', $3)`, id, accountID, source); err != nil {
			t.Fatalf("seed client %s: %v", suffix, err)
		}
		return id
	}
	insertClient := func(suffix string) string {
		return insertClientWith(suffix, "", "dcr")
	}
	insertConsent := func(agentID, clientID, humanID string, at time.Time) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `
insert into oauth_consents (account_id, client_id, scope, act_account_id, created_at, updated_at)
values ($1, $2, 'mcp:message.read', $3, $4, $4)`, agentID, clientID, humanID, at); err != nil {
			t.Fatalf("seed consent: %v", err)
		}
	}
	insertCode := func(agentID, clientID, humanID string, at time.Time, hashSuffix string) {
		t.Helper()
		act := sql.NullString{String: humanID, Valid: humanID != ""}
		if _, err := db.ExecContext(ctx, `
insert into oauth_authorization_codes
  (code_hash, client_id, account_id, act_account_id, redirect_uri, code_challenge, scope, expires_at, created_at)
values ($1, $2, $3, $4, 'https://client.example/cb', 'challenge', 'mcp:message.read', now() + interval '1 hour', $5)`,
			prefix+"-code-"+hashSuffix, clientID, agentID, act, at); err != nil {
			t.Fatalf("seed authorization code: %v", err)
		}
	}

	humanA := insertAccount("human-a", 1, prefix+"-a@example.test")
	humanB1 := insertAccount("human-b1", 1, prefix+"-b1@example.test")
	humanB2 := insertAccount("human-b2", 1, prefix+"-b2@example.test")
	humanEZ := insertAccount("human-ez", 1, prefix+"-ez@example.test")
	humanEA := insertAccount("human-ea", 1, prefix+"-ea@example.test")
	agentA := insertAccount("agent-a", 2, "")
	agentB := insertAccount("agent-b", 2, "")
	agentC := insertAccount("agent-c", 2, "")
	agentD := insertAccount("agent-d", 2, "")
	agentE := insertAccount("agent-e", 2, "")
	agentF := insertAccount("agent-f", 2, "")
	humanF := insertAccount("human-f", 1, prefix+"-f@example.test")
	insertProfile(agentA, "Agent A")
	clientA := insertClient("a")
	clientB := insertClient("b")
	clientC := insertClient("c")
	clientD := insertClient("d")
	clientE := insertClient("e")
	clientF := insertClient("f")
	// G/H: verify the defensive DCR account_id backfill/cleanup and that
	// legacy source=agent global bindings are preserved.
	clientG := insertClientWith("g", agentA, "dcr")
	clientH := insertClientWith("h", agentA, "agent")

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// A: single human consent.
	insertConsent(agentA, clientA, humanA, base.Add(2*time.Hour))
	// B: consent row points at the later human, authorization history reveals the
	// earlier human (consent PK overwrote act_account_id in the old flow).
	insertConsent(agentB, clientB, humanB1, base.Add(3*time.Hour))
	insertCode(agentB, clientB, humanB2, base.Add(1*time.Hour), "b")
	// C: no consent/authorization at all → stays ownerless.
	_ = clientC
	// D: legacy self-authorized code with NULL act_account_id → ownerless.
	insertCode(agentD, clientD, "", base.Add(time.Hour), "d")
	// E: consent row was overwritten by a later human (lexicographically earlier
	// account id) but the authorization code history proves the first human.
	insertCode(agentE, clientE, humanEZ, base.Add(time.Hour), "e")
	insertConsent(agentE, clientE, humanEA, base.Add(time.Hour))
	// F: only a consent row exists (no human authorization code) → fallback.
	insertConsent(agentF, clientF, humanF, base.Add(2*time.Hour))

	ids := []string{humanA, humanB1, humanB2, humanEZ, humanEA, humanF, agentA, agentB, agentC, agentD, agentE, agentF}
	clients := []string{clientA, clientB, clientC, clientD, clientE, clientF, clientG, clientH}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = db.ExecContext(ctx, `delete from agent_client_bindings where client_id = any($1::text[])`, clients)
		_, _ = db.ExecContext(ctx, `delete from agent_owners where agent_account_id = any($1::text[])`, ids)
		_, _ = db.ExecContext(ctx, `delete from oauth_authorization_codes where client_id = any($1::text[])`, clients)
		_, _ = db.ExecContext(ctx, `delete from oauth_consents where client_id = any($1::text[])`, clients)
		_, _ = db.ExecContext(ctx, `delete from oauth_clients where client_id = any($1::text[])`, clients)
		_, _ = db.ExecContext(ctx, `delete from profiles where account_id = any($1::text[])`, ids)
		_, _ = db.ExecContext(ctx, `delete from accounts where account_id = any($1::text[])`, ids)
	})

	runMigration := func() {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin migration tx: %v", err)
		}
		for _, migration := range migrations {
			if _, err := tx.ExecContext(ctx, migration); err != nil {
				_ = tx.Rollback()
				t.Fatalf("apply ownership migration: %v", err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit ownership migrations: %v", err)
		}
	}
	runMigration()
	runMigration() // idempotent re-run

	ownerOf := func(agentID string) (string, bool) {
		t.Helper()
		var owner string
		err := db.QueryRowContext(ctx, `select owner_account_id from agent_owners where agent_account_id = $1`, agentID).Scan(&owner)
		if err == sql.ErrNoRows {
			return "", false
		}
		if err != nil {
			t.Fatalf("read owner for %s: %v", agentID, err)
		}
		return owner, true
	}
	if owner, ok := ownerOf(agentA); !ok || owner != humanA {
		t.Fatalf("agent A owner = %q ok=%v, want %q", owner, ok, humanA)
	}
	if owner, ok := ownerOf(agentB); !ok || owner != humanB2 {
		t.Fatalf("agent B owner = %q ok=%v, want earliest human %q", owner, ok, humanB2)
	}
	if _, ok := ownerOf(agentC); ok {
		t.Fatal("ownerless agent C got an owner row")
	}
	if _, ok := ownerOf(agentD); ok {
		t.Fatal("NULL-act legacy agent D got an owner row")
	}
	if owner, ok := ownerOf(agentE); !ok || owner != humanEZ {
		t.Fatalf("agent E owner = %q ok=%v, want authorization-history human %q (not overwritten consent %q)", owner, ok, humanEZ, humanEA)
	}
	if owner, ok := ownerOf(agentF); !ok || owner != humanF {
		t.Fatalf("agent F consent-fallback owner = %q ok=%v, want %q", owner, ok, humanF)
	}

	var displayName string
	if err := db.QueryRowContext(ctx, `select display_name from profiles where account_id = $1`, agentA).Scan(&displayName); err != nil {
		t.Fatalf("profile untouched check: %v", err)
	}
	if displayName != "Agent A" {
		t.Fatalf("profile display_name = %q, want Agent A", displayName)
	}
	var email string
	if err := db.QueryRowContext(ctx, `select email_normalized from accounts where account_id = $1`, agentA).Scan(&email); err != nil {
		t.Fatalf("account untouched check: %v", err)
	}
	if email != "" {
		t.Fatalf("agent email changed by migration: %q", email)
	}

	// Defensive backfill: accidental DCR account_id becomes a per-owner binding
	// and the global column is cleared; source=agent keeps its global binding.
	var bindingAgent string
	if err := db.QueryRowContext(ctx, `
select agent_account_id from agent_client_bindings where owner_account_id = $1 and client_id = $2`,
		humanA, clientG).Scan(&bindingAgent); err != nil || bindingAgent != agentA {
		t.Fatalf("DCR account_id backfill binding = %q err=%v, want %q", bindingAgent, err, agentA)
	}
	var dcrAccount sql.NullString
	if err := db.QueryRowContext(ctx, `select account_id from oauth_clients where client_id = $1`, clientG).Scan(&dcrAccount); err != nil {
		t.Fatalf("read DCR account_id: %v", err)
	}
	if dcrAccount.Valid && dcrAccount.String != "" {
		t.Fatalf("DCR global account_id was not cleared: %q", dcrAccount.String)
	}
	var agentSourceAccount sql.NullString
	if err := db.QueryRowContext(ctx, `select account_id from oauth_clients where client_id = $1`, clientH).Scan(&agentSourceAccount); err != nil {
		t.Fatalf("read source=agent account_id: %v", err)
	}
	if !agentSourceAccount.Valid || agentSourceAccount.String != agentA {
		t.Fatalf("source=agent global account_id = %v, want %q", agentSourceAccount, agentA)
	}
}
