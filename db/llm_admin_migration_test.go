package db

import (
	"strings"
	"testing"
)

// TestLLMAdminMigrationIsAdditiveAndIdempotent guards 042: provider/cached_tokens
// columns, the llm_providers table, one-default invariant and no key material.
func TestLLMAdminMigrationIsAdditiveAndIdempotent(t *testing.T) {
	migration := readMigration(t, "042_llm_admin.sql")

	required := []string{
		"alter table agent_runs\n  add column if not exists provider text not null default ''",
		"add column if not exists cached_tokens integer not null default 0",
		"create table if not exists llm_providers",
		"secret_name text not null default ''",
		"key_last4 text not null default ''",
		"llm_providers_single_default_idx",
		"where is_default",
		"agent_runs_created_provider_idx",
	}
	for _, fragment := range required {
		if !strings.Contains(migration, fragment) {
			t.Fatalf("migration 042 is missing %q", fragment)
		}
	}

	// The provider table must never carry an API-key value column.
	for _, forbidden := range []string{"api_key", "apikey", "encrypted_key"} {
		if strings.Contains(strings.ToLower(migration), forbidden) {
			t.Fatalf("migration 042 must not store key material (found %q)", forbidden)
		}
	}

	// Rollback notes in the header mention drop table; ignore comment lines.
	for _, line := range strings.Split(migration, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "drop table") {
			t.Fatalf("migration 042 must not drop tables: %q", trimmed)
		}
	}
}
