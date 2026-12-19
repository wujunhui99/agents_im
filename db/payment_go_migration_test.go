package db

import (
	"regexp"
	"testing"
)

// 044 is the Go payment BFF's PostgreSQL ledger. It must use unqualified table
// names so UAT's existing search_path=uat (and production's public) decide the
// schema, and it must never touch existing tables/data.
func TestPaymentGoMigrationIsAdditiveAndSearchPathScoped(t *testing.T) {
	migration := readMigration(t, "044_payment_go.sql")
	for _, pattern := range []string{
		`(?is)create\s+table\s+if\s+not\s+exists\s+payment_topups\s*\(`,
		`(?is)create\s+table\s+if\s+not\s+exists\s+payment_events\s*\(`,
		`(?is)dedupe_key\s+text\s+primary\s+key`,
		`(?is)provider_session_id\s+text`,
		`(?is)amount_cny\s+numeric`,
		`(?is)points_per_usd\s+bigint`,
		`(?is)status\s+text\s+not\s+null\s+default\s+'pending'`,
	} {
		if !regexp.MustCompile(pattern).MatchString(migration) {
			t.Fatalf("migration 044 missing required pattern %q", pattern)
		}
	}
	if regexp.MustCompile(`(?is)create\s+table\s+(if\s+not\s+exists\s+)?(public\.|uat\.|credit\.)`).MatchString(migration) {
		t.Fatal("payment tables must stay unqualified so the existing search_path selects the UAT/prod schema")
	}
	if regexp.MustCompile(`(?is)(drop\s+table|alter\s+table\s+[^;]*(accounts|credit_|payment_topups))`).MatchString(stripSQLComments(migration)) {
		t.Fatal("migration 044 must be additive: no drop/alter of existing tables in its up path")
	}
	if !regexp.MustCompile(`(?is)drop\s+table\s+if\s+exists\s+payment_events`).MatchString(migration) {
		t.Fatal("migration 044 must include the documented down/rollback statements")
	}
}

func stripSQLComments(sql string) string {
	return regexp.MustCompile(`(?m)--.*$`).ReplaceAllString(sql, "")
}
