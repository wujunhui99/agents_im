package config

import (
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Reviewer password login (issue #796) is an explicitly enabled, time-boxed
// exception for exactly one existing account_type=test account used by
// marketplace reviewers. It is OFF by default and must fail closed on missing
// or invalid configuration.
const (
	envReviewLoginEnabled      = "REVIEW_LOGIN_ENABLED"
	envReviewLoginEmail        = "REVIEW_LOGIN_EMAIL"
	envReviewLoginPasswordHash = "REVIEW_LOGIN_PASSWORD_HASH"
	envReviewLoginExpiresAt    = "REVIEW_LOGIN_EXPIRES_AT"
)

// ReviewLoginConfig holds the identity-side reviewer login configuration.
// PasswordHash is a bcrypt hash read from the environment; plaintext passwords
// are never stored or accepted.
type ReviewLoginConfig struct {
	Enabled      bool
	Email        string    // normalized lowercase allowlisted reviewer email
	PasswordHash string    // bcrypt hash of the reviewer password
	ExpiresAt    time.Time // zero means no automatic expiry
}

// Active reports whether the feature is enabled, fully configured and not
// past its optional expiry.
func (c ReviewLoginConfig) Active(now time.Time) bool {
	if !c.Enabled || strings.TrimSpace(c.Email) == "" || strings.TrimSpace(c.PasswordHash) == "" {
		return false
	}
	if !c.ExpiresAt.IsZero() && !now.Before(c.ExpiresAt) {
		return false
	}
	return true
}

// Matches reports whether the submitted email is the configured reviewer email
// while the feature is active. Callers must still verify the configured bcrypt
// hash and require the resolved account to be account_type=test.
func (c ReviewLoginConfig) Matches(email string, now time.Time) bool {
	if !c.Active(now) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(email), strings.TrimSpace(c.Email))
}

// LoadReviewLoginConfigFromEnv reads the reviewer login configuration from the
// environment. Unset/disabled means off (other values are ignored so a
// disabled deployment cannot be half-configured). When explicitly enabled, a
// valid email and bcrypt hash are required; any invalid value returns an error
// so callers fail closed. Error messages never include configured values.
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
	email, err := normalizeReviewEmail(getenv(envReviewLoginEmail))
	if err != nil {
		return ReviewLoginConfig{}, err
	}
	hash := strings.TrimSpace(getenv(envReviewLoginPasswordHash))
	if hash == "" {
		return ReviewLoginConfig{}, fmt.Errorf("%s is required when %s=true", envReviewLoginPasswordHash, envReviewLoginEnabled)
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return ReviewLoginConfig{}, fmt.Errorf("%s must be a valid bcrypt hash", envReviewLoginPasswordHash)
	}
	var expiresAt time.Time
	if rawExpiry := strings.TrimSpace(getenv(envReviewLoginExpiresAt)); rawExpiry != "" {
		parsed, err := time.Parse(time.RFC3339, rawExpiry)
		if err != nil {
			return ReviewLoginConfig{}, fmt.Errorf("%s must be an RFC3339 timestamp", envReviewLoginExpiresAt)
		}
		expiresAt = parsed
	}
	return ReviewLoginConfig{
		Enabled:      true,
		Email:        email,
		PasswordHash: hash,
		ExpiresAt:    expiresAt,
	}, nil
}

func normalizeReviewEmail(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("%s is required when %s=true", envReviewLoginEmail, envReviewLoginEnabled)
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || !strings.EqualFold(strings.TrimSpace(parsed.Address), value) {
		return "", fmt.Errorf("%s must be a valid bare email address", envReviewLoginEmail)
	}
	email := strings.ToLower(strings.TrimSpace(parsed.Address))
	if !strings.Contains(email, "@") || len(email) > 254 {
		return "", fmt.Errorf("%s must be a valid bare email address", envReviewLoginEmail)
	}
	return email, nil
}
