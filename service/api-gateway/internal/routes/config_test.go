package routes

import (
	"strings"
	"testing"
	"time"
)

func TestParseDefaultsAndAuthForms(t *testing.T) {
	document := `
version: 1
defaults:
  timeout: 2500ms
  auth: public
  emit_default_values: false
routes:
  - id: public-route
    method: get
    path: /public
    kind: handler
    handler: demo.ok
  - id: protected-route
    method: GET
    path: /protected
    kind: handler
    handler: demo.ok
    auth: required
    timeout: 1s
  - id: mapped-auth
    method: GET
    path: /mapped
    kind: handler
    handler: demo.ok
    auth:
      required: true
      roles: [admin]
    rate_limit:
      rps: 5
      burst: 10
`
	cfg, err := Parse([]byte(document))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Version != 1 {
		t.Fatalf("version=%d", cfg.Version)
	}
	if got := cfg.Defaults.Timeout.Value(); got != 2500*time.Millisecond {
		t.Fatalf("defaults.timeout=%s", got)
	}
	if cfg.Defaults.Auth.Required == nil || *cfg.Defaults.Auth.Required {
		t.Fatalf("defaults.auth should be public, got %+v", cfg.Defaults.Auth)
	}
	if cfg.Defaults.EmitDefaultValues == nil || *cfg.Defaults.EmitDefaultValues {
		t.Fatalf("defaults.emit_default_values should be false")
	}
	if len(cfg.Routes) != 3 {
		t.Fatalf("routes=%d", len(cfg.Routes))
	}
	if cfg.Routes[0].Method != "get" {
		t.Fatalf("raw method should keep original casing until validation, got %q", cfg.Routes[0].Method)
	}
	if cfg.Routes[1].Auth.Required == nil || !*cfg.Routes[1].Auth.Required {
		t.Fatalf("route auth shorthand not parsed: %+v", cfg.Routes[1].Auth)
	}
	if cfg.Routes[2].Auth.Required == nil || !*cfg.Routes[2].Auth.Required {
		t.Fatalf("route auth mapping not parsed: %+v", cfg.Routes[2].Auth)
	}
	if len(cfg.Routes[2].Auth.Roles) != 1 || cfg.Routes[2].Auth.Roles[0] != "admin" {
		t.Fatalf("roles=%v", cfg.Routes[2].Auth.Roles)
	}
	if cfg.Routes[2].RateLimit == nil || cfg.Routes[2].RateLimit.RPS != 5 || cfg.Routes[2].RateLimit.Burst != 10 {
		t.Fatalf("rate_limit=%+v", cfg.Routes[2].RateLimit)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	_, err := Parse([]byte(`
version: 1
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
    typo_field: true
`))
	if err == nil || !strings.Contains(err.Error(), "typo_field") {
		t.Fatalf("expected unknown-field error, got %v", err)
	}
}

func TestParseRejectsInvalidDuration(t *testing.T) {
	_, err := Parse([]byte(`
version: 1
defaults:
  timeout: soon
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
`))
	if err == nil || !strings.Contains(err.Error(), "invalid duration") {
		t.Fatalf("expected invalid duration error, got %v", err)
	}
}

func TestParseRejectsEmptyDocumentAndMultipleDocuments(t *testing.T) {
	if _, err := Parse(nil); err == nil {
		t.Fatal("empty document should fail")
	}
	if _, err := Parse([]byte("version: 1\nroutes: []\n---\nversion: 1\n")); err == nil {
		t.Fatal("multiple documents should fail")
	}
}

func TestParseAcceptsDefaultAuthRequired(t *testing.T) {
	cfg, err := Parse([]byte(`
version: 1
defaults:
  auth: required
routes:
  - id: a
    method: GET
    path: /a
    kind: handler
    handler: demo.ok
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Defaults.Auth.Required == nil || !*cfg.Defaults.Auth.Required {
		t.Fatalf("defaults.auth required not parsed")
	}
}
