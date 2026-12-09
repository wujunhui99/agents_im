package db

import (
	"strings"
	"testing"
)

// TestAgentRuntimeMigrationIsAdditiveAndIdempotent guards the two properties a
// UAT-only migration must keep: it adds the required runtime columns/tables and
// every rename/DDL is guarded so re-running it is a no-op.
func TestAgentRuntimeMigrationIsAdditiveAndIdempotent(t *testing.T) {
	migration := readMigration(t, "041_agent_runtime.sql")

	required := []string{
		"add column if not exists agent_kind",
		"add column if not exists owner_account_id",
		"add column if not exists status",
		"add column if not exists model_provider",
		"add column if not exists model_name",
		"add column if not exists system_prompt",
		"create table if not exists agent_runs",
		"create table if not exists agent_conversation_state",
		"idempotency_key",
		"agent_runs_idempotency_key_uidx",
		"last_seen_seq",
		"credit_reserved",
		"credit_charged",
	}
	for _, fragment := range required {
		if !strings.Contains(migration, fragment) {
			t.Fatalf("migration 041 is missing %q", fragment)
		}
	}

	// The legacy append-only audit table must be preserved, not dropped.
	if strings.Contains(strings.ToLower(migration), "drop table if exists agent_runs_audit") ||
		strings.Contains(strings.ToLower(migration), "drop table agent_runs_audit") {
		t.Fatal("migration 041 must never drop the legacy audit table")
	}
	if !strings.Contains(migration, "alter table agent_runs rename to agent_runs_audit") {
		t.Fatal("migration 041 must rename the legacy audit table instead of dropping it")
	}
	if !strings.Contains(migration, "information_schema") {
		t.Fatal("migration 041 rename/index guards must be idempotent")
	}
}
