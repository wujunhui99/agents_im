package token

import (
	"testing"
	"time"
)

func TestIssueServiceAgentRoundTrip(t *testing.T) {
	manager := NewHMACTokenManager("test-secret", time.Hour)
	raw, claims, err := manager.IssueServiceAgent("1001", "agt_AAAAAAAAAAAAAAAAAAAAAA", "seed@internal.local", 30*time.Minute)
	if err != nil {
		t.Fatalf("IssueServiceAgent: %v", err)
	}
	if claims.AccountType != AccountTypeServiceAgent {
		t.Fatalf("account type = %q, want %q", claims.AccountType, AccountTypeServiceAgent)
	}
	if claims.Audience != "agents-im-internal" || claims.Scope != "agent.runtime" {
		t.Fatalf("audience/scope = %q/%q", claims.Audience, claims.Scope)
	}
	parsed, err := manager.Validate(raw)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if parsed.UserID != "1001" || parsed.PublicUserID != "agt_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("parsed claims = %+v", parsed)
	}
	if !parsed.IsServiceAgent() {
		t.Fatal("parsed token must be a service agent token")
	}
	if parsed.Kind() != "agent" {
		t.Fatalf("Kind() = %q, want agent", parsed.Kind())
	}
}

func TestIssueServiceAgentRequiresSubject(t *testing.T) {
	manager := NewHMACTokenManager("test-secret", time.Hour)
	if _, _, err := manager.IssueServiceAgent(" ", "", "", time.Hour); err == nil {
		t.Fatal("expected subject error")
	}
}
