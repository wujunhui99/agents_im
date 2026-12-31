package config

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func reviewLoginEnv(enabled, email, hash, expiry string) func(string) string {
	values := map[string]string{
		envReviewLoginEnabled:      enabled,
		envReviewLoginEmail:        email,
		envReviewLoginPasswordHash: hash,
		envReviewLoginExpiresAt:    expiry,
	}
	return func(key string) string { return values[key] }
}

func testReviewHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	return string(hash)
}

func TestReviewLoginConfigDefaultOff(t *testing.T) {
	cfg, err := LoadReviewLoginConfigFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	if cfg.Enabled || cfg.Active(time.Now()) || cfg.Matches("reviewer@example.test", time.Now()) {
		t.Fatalf("review login must be disabled by default: %+v", cfg)
	}
	if cfg.PasswordHash != "" || cfg.Email != "" || !cfg.ExpiresAt.IsZero() {
		t.Fatalf("default config must be zero: %+v", cfg)
	}
}

func TestReviewLoginConfigDisabledIgnoresInvalidValues(t *testing.T) {
	cfg, err := LoadReviewLoginConfigFromEnv(reviewLoginEnv("false", "not-an-email", "plaintext-password", "not-a-time"))
	if err != nil {
		t.Fatalf("disabled config must not fail: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("disabled config must stay disabled")
	}
}

func TestReviewLoginConfigLoadsEnabledConfig(t *testing.T) {
	hash := testReviewHash(t, "reviewer-password")
	expiry := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	cfg, err := LoadReviewLoginConfigFromEnv(reviewLoginEnv("true", "  Reviewer@Example.Test ", hash, expiry.Format(time.RFC3339)))
	if err != nil {
		t.Fatalf("enabled config: %v", err)
	}
	if !cfg.Enabled || cfg.Email != "reviewer@example.test" || cfg.PasswordHash != hash {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.ExpiresAt.Equal(expiry) {
		t.Fatalf("expires_at = %v, want %v", cfg.ExpiresAt, expiry)
	}
	if !cfg.Active(time.Now()) {
		t.Fatal("config should be active before expiry")
	}
	if !cfg.Matches("Reviewer@example.test", time.Now()) {
		t.Fatal("configured email should match case-insensitively")
	}
	if cfg.Matches("reviewer+other@example.test", time.Now()) {
		t.Fatal("different email must not match")
	}
	if cfg.Active(expiry) || cfg.Matches("reviewer@example.test", expiry.Add(time.Second)) {
		t.Fatal("config must expire at REVIEW_LOGIN_EXPIRES_AT")
	}
}

func TestReviewLoginConfigRejectsInvalidEnabledConfig(t *testing.T) {
	hash := testReviewHash(t, "reviewer-password")
	cases := []struct {
		name string
		env  func(string) string
	}{
		{"invalid enabled bool", reviewLoginEnv("yes-please", "reviewer@example.test", hash, "")},
		{"missing email", reviewLoginEnv("true", "", hash, "")},
		{"invalid email", reviewLoginEnv("true", "not-an-email", hash, "")},
		{"email with display name", reviewLoginEnv("true", "Reviewer <reviewer@example.test>", hash, "")},
		{"missing hash", reviewLoginEnv("true", "reviewer@example.test", "", "")},
		{"plaintext password", reviewLoginEnv("true", "reviewer@example.test", "plaintext-password", "")},
		{"malformed bcrypt hash", reviewLoginEnv("true", "reviewer@example.test", "$2a$10$too-short", "")},
		{"invalid expiry", reviewLoginEnv("true", "reviewer@example.test", hash, "tomorrow")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadReviewLoginConfigFromEnv(tc.env)
			if err == nil {
				t.Fatalf("expected error, got config %+v", cfg)
			}
			if strings.Contains(err.Error(), hash) {
				t.Fatal("config error must not leak the configured hash")
			}
			if cfg.Enabled {
				t.Fatal("invalid config must fail closed")
			}
		})
	}
}
