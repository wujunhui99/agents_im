package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
)

func TestServiceAuthorizerAcceptsAgentServiceToken(t *testing.T) {
	manager := token.NewHMACTokenManager("test-secret", time.Hour)
	raw, _, err := manager.IssueServiceAgent("1002", "agt_self", "a@internal.local", time.Hour)
	if err != nil {
		t.Fatalf("IssueServiceAgent: %v", err)
	}
	authorizer := &ServiceAuthorizer{Manager: manager, AccountID: "1002", PublicID: "agt_self"}
	request := httptest.NewRequest("POST", "/internal/friend-requests", nil)
	request.Header.Set("Authorization", "Bearer "+raw)
	if err := authorizer.Authorize(request); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
}

func TestServiceAuthorizerRejectsHumanAndMismatchedTokens(t *testing.T) {
	manager := token.NewHMACTokenManager("test-secret", time.Hour)
	human, _, err := manager.IssueForAccount("1001", "hum_x", "h@example.test", "human", "d", "ip")
	if err != nil {
		t.Fatalf("IssueForAccount: %v", err)
	}
	authorizer := &ServiceAuthorizer{Manager: manager, AccountID: "1002", PublicID: "agt_self"}
	request := httptest.NewRequest("POST", "/internal/friend-requests", nil)
	request.Header.Set("Authorization", "Bearer "+human)
	if err := authorizer.Authorize(request); err == nil {
		t.Fatal("human token must be rejected")
	}

	other, _, err := manager.IssueServiceAgent("9999", "agt_other", "", time.Hour)
	if err != nil {
		t.Fatalf("IssueServiceAgent: %v", err)
	}
	request = httptest.NewRequest("POST", "/internal/friend-requests", nil)
	request.Header.Set("Authorization", "Bearer "+other)
	if err := authorizer.Authorize(request); err == nil {
		t.Fatal("another Agent's service token must be rejected")
	}
}
