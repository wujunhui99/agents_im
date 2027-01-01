package config

import (
	"strings"
	"testing"
)

func TestResolveRequiresDataSource(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("AGENTS_IM_POSTGRES_DSN", "")
	t.Setenv("POSTGRES_DSN", "")
	if _, err := (Config{}).Resolve(); err == nil || !strings.Contains(err.Error(), "DataSource") {
		t.Fatalf("Resolve error = %v, want DataSource error", err)
	}
}

func TestResolveFailsClosedOnEmptyJWTSecretInProduction(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("AGENTS_IM_ENV", "production")
	cfg := Config{}
	if _, err := cfg.Resolve(); err == nil || !strings.Contains(err.Error(), "AccessSecret") {
		t.Fatalf("Resolve error = %v, want AccessSecret error", err)
	}

	cfg.Auth.AccessSecret = "secret"
	resolved, err := cfg.Resolve()
	if err != nil {
		t.Fatalf("Resolve with secret: %v", err)
	}
	if resolved.Port != defaultPort || resolved.Name != defaultName {
		t.Fatalf("defaults = %+v", resolved)
	}
}

func TestResolveSchemaValidation(t *testing.T) {
	t.Setenv("AGENTS_IM_ENV", "")
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("CREDIT_SCHEMA", "")

	resolved, err := (Config{Schema: " credit "}).Resolve()
	if err != nil {
		t.Fatalf("Resolve valid schema: %v", err)
	}
	if resolved.Schema != "credit" {
		t.Fatalf("Schema = %q, want credit", resolved.Schema)
	}

	if _, err := (Config{Schema: "credit;drop schema public"}).Resolve(); err == nil ||
		!strings.Contains(err.Error(), "Schema") {
		t.Fatalf("Resolve invalid schema error = %v, want Schema error", err)
	}

	resolved, err = (Config{}).Resolve()
	if err != nil {
		t.Fatalf("Resolve empty schema: %v", err)
	}
	if resolved.Schema != "" {
		t.Fatalf("empty Schema = %q, want empty", resolved.Schema)
	}

	t.Setenv("CREDIT_SCHEMA", "credit")
	resolved, err = (Config{}).Resolve()
	if err != nil {
		t.Fatalf("Resolve env schema: %v", err)
	}
	if resolved.Schema != "credit" {
		t.Fatalf("CREDIT_SCHEMA fallback = %q, want credit", resolved.Schema)
	}
}
