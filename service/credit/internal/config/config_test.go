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
