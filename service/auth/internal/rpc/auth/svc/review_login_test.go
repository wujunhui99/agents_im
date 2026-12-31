package svc

import (
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func clearReviewLoginEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"REVIEW_LOGIN_ENABLED", "REVIEW_LOGIN_EMAIL", "REVIEW_LOGIN_PASSWORD_HASH", "REVIEW_LOGIN_EXPIRES_AT"} {
		t.Setenv(key, "")
	}
}

func TestLoadReviewLoginConfigDefaultsOff(t *testing.T) {
	clearReviewLoginEnv(t)
	cfg := loadReviewLoginConfig()
	if cfg.Enabled || cfg.Active(time.Now()) {
		t.Fatalf("review login must default off: %+v", cfg)
	}
}

func TestLoadReviewLoginConfigFailsClosedOnInvalidConfig(t *testing.T) {
	clearReviewLoginEnv(t)
	t.Setenv("REVIEW_LOGIN_ENABLED", "true")
	t.Setenv("REVIEW_LOGIN_EMAIL", "reviewer@example.test")
	t.Setenv("REVIEW_LOGIN_PASSWORD_HASH", "plaintext-password")
	cfg := loadReviewLoginConfig()
	if cfg.Enabled || cfg.Active(time.Now()) {
		t.Fatalf("invalid hash must fail closed: %+v", cfg)
	}
}

func TestLoadReviewLoginConfigLoadsValidConfig(t *testing.T) {
	clearReviewLoginEnv(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("reviewer-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	t.Setenv("REVIEW_LOGIN_ENABLED", "true")
	t.Setenv("REVIEW_LOGIN_EMAIL", "Reviewer@Example.Test")
	t.Setenv("REVIEW_LOGIN_PASSWORD_HASH", string(hash))
	cfg := loadReviewLoginConfig()
	if !cfg.Enabled || cfg.Email != "reviewer@example.test" || cfg.PasswordHash != string(hash) {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.Active(time.Now()) {
		t.Fatal("valid config should be active")
	}
}
