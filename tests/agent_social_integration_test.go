//go:build integration

package tests

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// TestAgentSocialMigrationDefaultsAndDirectoryRules verifies migration 052 on
// a real PostgreSQL database: safe defaults (owner_only visibility, org
// directory/auto-connect off), idempotent re-run, append-only audit, and the
// directory SQL helpers for owner approval / org auto-connect / card visibility.
func TestAgentSocialMigrationDefaultsAndDirectoryRules(t *testing.T) {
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
	if _, err := lockConn.ExecContext(ctx, `select pg_advisory_lock(738001)`); err != nil {
		t.Fatalf("acquire social test lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = lockConn.ExecContext(context.Background(), `select pg_advisory_unlock(738001)`)
		_ = lockConn.Close()
	})

	body, err := os.ReadFile(filepath.Join(repositoryRoot(t), "db", "migrations", "052_agent_social_org_p1.sql"))
	if err != nil {
		t.Fatalf("read migration 052: %v", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := db.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("apply migration 052 attempt %d: %v", attempt+1, err)
		}
	}

	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("itp1-%d", uniq)
	insertAccount := func(suffix string, accountType int) string {
		t.Helper()
		id := prefix + "-" + suffix
		kind := "hum"
		if accountType == 2 {
			kind = "agt"
		}
		if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, public_id)
values ($1, $2, $3, agents_im_public_id($4))`, id, accountType, fmt.Sprintf("%s@example.test", id), kind); err != nil {
			t.Fatalf("seed account %s: %v", suffix, err)
		}
		if _, err := db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $2)`, id, suffix); err != nil {
			t.Fatalf("seed profile %s: %v", suffix, err)
		}
		return id
	}
	ownerA := insertAccount("owner-a", 1)
	ownerB := insertAccount("owner-b", 1)
	agentA := insertAccount("agent-a", 2)
	agentB := insertAccount("agent-b", 2)
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = db.ExecContext(cleanup, `delete from organizations where created_by = $1`, ownerA)
		_, _ = db.ExecContext(cleanup, `delete from agent_profiles where account_id = any($1)`, []string{agentA, agentB})
		_, _ = db.ExecContext(cleanup, `delete from agent_owners where agent_account_id = any($1)`, []string{agentA, agentB})
		_, _ = db.ExecContext(cleanup, `delete from accounts where account_id = any($1)`, []string{ownerA, ownerB, agentA, agentB})
	})

	// Defaults: visibility owner_only, org policy flags false.
	var visibility string
	if err := db.QueryRowContext(ctx, `
insert into agent_profiles (account_id, description) values ($1, 'a') returning visibility`, agentA).Scan(&visibility); err != nil {
		t.Fatalf("insert agent_profile: %v", err)
	}
	if visibility != "owner_only" {
		t.Fatalf("default visibility = %q, want owner_only", visibility)
	}
	if _, err := db.ExecContext(ctx, `insert into agent_profiles (account_id, description) values ($1, 'b') returning account_id`, agentB); err != nil {
		t.Fatalf("insert second agent_profile: %v", err)
	}
	if _, err := db.ExecContext(ctx, `insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2), ($3, $4)`, agentA, ownerA, agentB, ownerB); err != nil {
		t.Fatalf("seed owners: %v", err)
	}
	orgID := time.Now().UnixNano() / 1000
	if orgID < 1000000 {
		orgID += 1000000
	}
	var orgPublic string
	if err := db.QueryRowContext(ctx, `
insert into organizations (org_id, name, invite_code, created_by)
values ($1, 'P1 IT Org', $2, $3)
returning public_id`, orgID, prefix+"-invite", ownerA).Scan(&orgPublic); err != nil {
		t.Fatalf("insert organization: %v", err)
	}
	var directoryEnabled, autoConnectEnabled bool
	if err := db.QueryRowContext(ctx, `
select agent_directory_enabled, agent_auto_connect_enabled from organizations where org_id = $1`, orgID).
		Scan(&directoryEnabled, &autoConnectEnabled); err != nil {
		t.Fatalf("read org policy defaults: %v", err)
	}
	if directoryEnabled || autoConnectEnabled {
		t.Fatalf("org policy defaults = %v/%v, want false/false", directoryEnabled, autoConnectEnabled)
	}

	// Invalid visibility is rejected by the CHECK constraint.
	if _, err := db.ExecContext(ctx, `update agent_profiles set visibility = 'public' where account_id = $1`, agentA); err == nil {
		t.Fatal("invalid visibility value was accepted")
	}

	dir := publicidpg.New(postgres.New(dsn))
	// Cross-owner Agent request requires owner approval; same owner does not.
	required, err := dir.RequiresOwnerApproval(ctx, agentA, agentB)
	if err != nil || !required {
		t.Fatalf("RequiresOwnerApproval(cross-owner) = %v err=%v, want true", required, err)
	}
	insertOwnership := func(agent, owner string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `update agent_owners set owner_account_id = $2 where agent_account_id = $1`, agent, owner); err != nil {
			t.Fatalf("update owner: %v", err)
		}
	}
	insertOwnership(agentB, ownerA)
	required, err = dir.RequiresOwnerApproval(ctx, agentA, agentB)
	if err != nil || required {
		t.Fatalf("RequiresOwnerApproval(same-owner) = %v err=%v, want false", required, err)
	}
	// Restore distinct owners; enable org visibility + auto-connect.
	insertOwnership(agentB, ownerB)
	if _, err := db.ExecContext(ctx, `update agent_profiles set visibility = 'organization' where account_id = any($1::text[])`, []string{agentA, agentB}); err != nil {
		t.Fatalf("set visibility: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into organization_members (org_id, account_id, role, status) values
 ($1, $2, 1, 1), ($1, $3, 3, 1)`, orgID, ownerA, ownerB); err != nil {
		t.Fatalf("seed members: %v", err)
	}
	// Auto-connect is off by default -> not connected, no org card visibility.
	connected, err := dir.AreOrgAutoConnectedAgents(ctx, agentA, agentB)
	if err != nil || connected {
		t.Fatalf("auto-connect default = %v err=%v, want false", connected, err)
	}
	allowed, reason, err := dir.CanViewAgentCard(ctx, agentA, agentB)
	if err != nil || allowed {
		t.Fatalf("card visibility default = %v/%s err=%v, want false", allowed, reason, err)
	}
	// Enable both policies.
	if _, err := db.ExecContext(ctx, `update organizations set agent_directory_enabled = true, agent_auto_connect_enabled = true where org_id = $1`, orgID); err != nil {
		t.Fatalf("enable policy: %v", err)
	}
	connected, err = dir.AreOrgAutoConnectedAgents(ctx, agentA, agentB)
	if err != nil || !connected {
		t.Fatalf("auto-connect enabled = %v err=%v, want true", connected, err)
	}
	ids, err := dir.OrgAutoConnectedAgentIDs(ctx, agentA)
	if err != nil || len(ids) != 1 || ids[0] != agentB {
		t.Fatalf("OrgAutoConnectedAgentIDs = %v err=%v, want [%s]", ids, err, agentB)
	}
	allowed, reason, err = dir.CanViewAgentCard(ctx, agentA, agentB)
	if err != nil || !allowed || reason != "friend" {
		t.Fatalf("card visibility auto-connect = %v/%s err=%v, want true/friend", allowed, reason, err)
	}
	records, total, err := dir.ListOrganizationAgents(ctx, fmt.Sprintf("%d", orgID), 10, 0)
	if err != nil || total != 2 || len(records) != 2 {
		t.Fatalf("ListOrganizationAgents = %+v total=%d err=%v", records, total, err)
	}
	// Owner B removed/banned -> agent B disappears from directory and auto-connect.
	if _, err := db.ExecContext(ctx, `update organization_members set status = 3 where org_id = $1 and account_id = $2`, orgID, ownerB); err != nil {
		t.Fatalf("ban owner B: %v", err)
	}
	records, total, err = dir.ListOrganizationAgents(ctx, fmt.Sprintf("%d", orgID), 10, 0)
	if err != nil || total != 1 || len(records) != 1 || records[0].AgentAccountID != agentA {
		t.Fatalf("directory after ban = %+v total=%d err=%v", records, total, err)
	}
	connected, err = dir.AreOrgAutoConnectedAgents(ctx, agentA, agentB)
	if err != nil || connected {
		t.Fatalf("auto-connect after ban = %v err=%v, want false", connected, err)
	}

	// Append-only audit: update/delete must fail.
	if _, err := db.ExecContext(ctx, `
insert into agent_social_audit (action, actor_account_id, org_id, detail)
values ('test_action', $1, $2, '{}'::jsonb)`, ownerA, orgID); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	if _, err := db.ExecContext(ctx, `update agent_social_audit set action = 'tampered' where actor_account_id = $1`, ownerA); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("audit update error = %v, want append-only rejection", err)
	}
	if _, err := db.ExecContext(ctx, `delete from agent_social_audit where actor_account_id = $1`, ownerA); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("audit delete error = %v, want append-only rejection", err)
	}
}
