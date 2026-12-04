package token

import (
	"testing"
	"time"
)

func TestIssueForAccountWithProviderCarriesAuthProviderClaim(t *testing.T) {
	m := NewHMACTokenManager("test-secret", time.Hour)

	raw, claims, err := m.IssueForAccountWithProvider(
		"1001", "hum_AAAAAAAAAAAAAAAAAAAAAA", "alice@example.test", "human", "google", "web", "")
	if err != nil {
		t.Fatalf("IssueForAccountWithProvider: %v", err)
	}
	if claims.AuthProvider != "google" {
		t.Fatalf("AuthProvider = %q, want google", claims.AuthProvider)
	}

	parsed, err := m.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.AuthProvider != "google" {
		t.Fatalf("parsed AuthProvider = %q, want google", parsed.AuthProvider)
	}
	if parsed.Kind() != "human" {
		t.Fatalf("parsed kind = %q, want human", parsed.Kind())
	}
}

func TestPasswordTokensHaveNoAuthProviderClaim(t *testing.T) {
	m := NewHMACTokenManager("test-secret", time.Hour)

	raw, claims, err := m.IssueForAccount("1001", "hum_AAAAAAAAAAAAAAAAAAAAAA", "alice@example.test", "human", "web", "")
	if err != nil {
		t.Fatalf("IssueForAccount: %v", err)
	}
	if claims.AuthProvider != "" {
		t.Fatalf("password token AuthProvider = %q, want empty", claims.AuthProvider)
	}
	parsed, err := m.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.AuthProvider != "" {
		t.Fatalf("legacy/password token parsed AuthProvider = %q, want empty", parsed.AuthProvider)
	}
}
