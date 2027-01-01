package credit

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestApplySearchPath(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://example")
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if err := applySearchPath(cfg, " credit "); err != nil {
		t.Fatalf("applySearchPath valid: %v", err)
	}
	if got := cfg.ConnConfig.RuntimeParams["search_path"]; got != "credit" {
		t.Fatalf("search_path = %q, want credit", got)
	}

	empty, err := pgxpool.ParseConfig("postgres://example")
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if err := applySearchPath(empty, ""); err != nil {
		t.Fatalf("applySearchPath empty: %v", err)
	}
	if _, ok := empty.ConnConfig.RuntimeParams["search_path"]; ok {
		t.Fatal("empty schema must leave the role search_path untouched")
	}

	if err := applySearchPath(empty, "credit;drop schema public"); err == nil {
		t.Fatal("invalid schema identifier must be rejected")
	}
}
