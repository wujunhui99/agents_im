package config

import (
	"strings"
	"testing"
	"time"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestDefaultPasskeyConfigIsDisabledAndProductionOnly(t *testing.T) {
	cfg := DefaultPasskeyConfig()
	if cfg.Enabled {
		t.Fatal("passkey must default to disabled")
	}
	if cfg.RPID != "agtim.xyz" || len(cfg.Origins) != 1 || cfg.Origins[0] != "https://agtim.xyz" {
		t.Fatalf("unexpected default RP config: %+v", cfg)
	}
	if cfg.ChallengeTTL != 5*time.Minute {
		t.Fatalf("default TTL = %s", cfg.ChallengeTTL)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must be valid: %v", err)
	}
}

func TestLoadPasskeyConfigFromEnvUsesEnvironmentOverride(t *testing.T) {
	cfg, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_ENABLED":                   "true",
		"PASSKEY_RP_ID":                     "uat.agtim.xyz",
		"PASSKEY_RP_NAME":                   "Agents IM UAT",
		"PASSKEY_ORIGINS":                   "https://uat.agtim.xyz, https://staging.uat.agtim.xyz",
		"PASSKEY_CHALLENGE_TTL":             "90s",
		"PASSKEY_REQUIRE_USER_VERIFICATION": "required",
		"PASSKEY_RESIDENT_KEY":              "required",
	}))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.Enabled || cfg.RPID != "uat.agtim.xyz" || cfg.RPName != "Agents IM UAT" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if len(cfg.Origins) != 2 || cfg.Origins[0] != "https://uat.agtim.xyz" {
		t.Fatalf("origins = %+v", cfg.Origins)
	}
	if cfg.ChallengeTTL != 90*time.Second || cfg.RequireUserVerification != "required" || cfg.ResidentKey != "required" {
		t.Fatalf("unexpected policy config: %+v", cfg)
	}
}

func TestLoadPasskeyConfigRejectsOriginsOutsideRP(t *testing.T) {
	_, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_RP_ID":   "agtim.xyz",
		"PASSKEY_ORIGINS": "https://evil.example",
	}))
	if err == nil || !strings.Contains(err.Error(), "not allowed by RP ID") {
		t.Fatalf("expected RP/Origin mismatch error, got %v", err)
	}
}

func TestLoadPasskeyConfigRejectsNonHTTPSOrigin(t *testing.T) {
	_, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_RP_ID":   "uat.agtim.xyz",
		"PASSKEY_ORIGINS": "http://uat.agtim.xyz",
	}))
	if err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("expected https error, got %v", err)
	}
}

func TestLoadPasskeyConfigAllowsHTTPOnlyForLoopback(t *testing.T) {
	if _, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_RP_ID":   "localhost",
		"PASSKEY_ORIGINS": "http://localhost:5173",
	})); err != nil {
		t.Fatalf("loopback http origin should be allowed: %v", err)
	}
}

func TestLoadPasskeyConfigRejectsOutOfRangeTTL(t *testing.T) {
	_, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_CHALLENGE_TTL": "1s",
	}))
	if err == nil || !strings.Contains(err.Error(), "TTL must be between") {
		t.Fatalf("expected TTL range error, got %v", err)
	}
}

func TestLoadPasskeyConfigRejectsInvalidPolicy(t *testing.T) {
	_, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_REQUIRE_USER_VERIFICATION": "sometimes",
	}))
	if err == nil || !strings.Contains(err.Error(), "user verification") {
		t.Fatalf("expected policy error, got %v", err)
	}
}

func TestLoadPasskeyConfigRejectsBadBoolean(t *testing.T) {
	_, err := LoadPasskeyConfigFromEnv(envMap(map[string]string{
		"PASSKEY_ENABLED": "yes-please",
	}))
	if err == nil {
		t.Fatal("expected boolean parse error")
	}
}

func TestOriginMatchesRPID(t *testing.T) {
	cases := []struct {
		host, rpID string
		want       bool
	}{
		{"agtim.xyz", "agtim.xyz", true},
		{"www.agtim.xyz", "agtim.xyz", true},
		{"uat.agtim.xyz", "uat.agtim.xyz", true},
		{"uat.agtim.xyz", "agtim.xyz", true},
		{"agtim.xyz", "uat.agtim.xyz", false},
		{"evilagtim.xyz", "agtim.xyz", false},
		{"agtim.xyz.evil.example", "agtim.xyz", false},
	}
	for _, tc := range cases {
		if got := originMatchesRPID(tc.host, tc.rpID); got != tc.want {
			t.Fatalf("originMatchesRPID(%q, %q) = %v, want %v", tc.host, tc.rpID, got, tc.want)
		}
	}
}
