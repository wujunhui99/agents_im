package config

import (
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
)

// Reviewer password login (issue #796) is OFF by default. The BFF only needs
// the enable switch and the allowlisted reviewer email: it forwards credentials
// to identity-rpc, which owns the bcrypt hash and the test-account check.
const (
	envReviewLoginEnabled = "REVIEW_LOGIN_ENABLED"
	envReviewLoginEmail   = "REVIEW_LOGIN_EMAIL"
)

// ReviewLoginConfig is the api-gateway BFF-side reviewer login gate.
type ReviewLoginConfig struct {
	Enabled bool
	Email   string // normalized lowercase allowlisted reviewer email
}

// Allows reports whether reviewer password login is enabled for exactly this
// email. Any missing/invalid configuration resolves to false (fail closed).
func (c ReviewLoginConfig) Allows(email string) bool {
	if !c.Enabled || strings.TrimSpace(c.Email) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(email), strings.TrimSpace(c.Email))
}

// LoadReviewLoginConfigFromEnv reads REVIEW_LOGIN_ENABLED / REVIEW_LOGIN_EMAIL.
// Unset or false means disabled; other values are ignored while disabled. When
// explicitly enabled a valid bare email is required, otherwise an error is
// returned so callers fail closed. Errors never include configured values.
func LoadReviewLoginConfigFromEnv(getenv func(string) string) (ReviewLoginConfig, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawEnabled := strings.TrimSpace(getenv(envReviewLoginEnabled))
	if rawEnabled == "" {
		return ReviewLoginConfig{}, nil
	}
	enabled, err := strconv.ParseBool(rawEnabled)
	if err != nil {
		return ReviewLoginConfig{}, fmt.Errorf("parse %s: must be a boolean", envReviewLoginEnabled)
	}
	if !enabled {
		return ReviewLoginConfig{}, nil
	}
	value := strings.TrimSpace(getenv(envReviewLoginEmail))
	if value == "" {
		return ReviewLoginConfig{}, fmt.Errorf("%s is required when %s=true", envReviewLoginEmail, envReviewLoginEnabled)
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || !strings.EqualFold(strings.TrimSpace(parsed.Address), value) {
		return ReviewLoginConfig{}, fmt.Errorf("%s must be a valid bare email address", envReviewLoginEmail)
	}
	email := strings.ToLower(strings.TrimSpace(parsed.Address))
	if !strings.Contains(email, "@") || len(email) > 254 {
		return ReviewLoginConfig{}, fmt.Errorf("%s must be a valid bare email address", envReviewLoginEmail)
	}
	return ReviewLoginConfig{Enabled: true, Email: email}, nil
}
