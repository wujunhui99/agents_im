package token

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIssueForAccountCarriesTypClaim(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	raw, claims, err := m.IssueForAccount("1001", "agt_AAAAAAAAAAAAAAAAAAAAAA", "agent@example.test", "agent", "web", "")
	if err != nil {
		t.Fatalf("IssueForAccount: %v", err)
	}
	if claims.AccountType != "agent" || claims.Kind() != "agent" {
		t.Fatalf("claims account type = %q, want agent", claims.AccountType)
	}

	// The wire payload must contain the contract `typ` claim.
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments", len(parts))
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload["typ"] != "agent" {
		t.Fatalf("typ claim = %v, want agent", payload["typ"])
	}

	parsed, err := m.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Kind() != "agent" {
		t.Fatalf("parsed kind = %q, want agent", parsed.Kind())
	}
}

func TestLegacyTokenWithoutTypIsHuman(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	header, _ := encodeJSON(tokenHeader{Algorithm: "HS256", Type: "JWT"})
	now := time.Now().UTC()
	payload, _ := encodeJSON(map[string]any{
		"sub":     "1001",
		"user_id": "1001",
		"jti":     "legacy",
		"iat":     now.Unix(),
		"exp":     now.Add(time.Hour).Unix(),
	})
	raw := header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(sign(header+"."+payload, m.secret))
	parsed, err := m.Parse(raw)
	if err != nil {
		t.Fatalf("parse legacy: %v", err)
	}
	if parsed.Kind() != "human" || parsed.AccountType != "human" {
		t.Fatalf("legacy account type = %q, want human", parsed.AccountType)
	}
}

func TestIssueDefaultsToHuman(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	_, claims, err := m.Issue("1001", "human@example.test", "web", "")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if claims.Kind() != "human" {
		t.Fatalf("Issue kind = %q, want human", claims.Kind())
	}
	if _, _, err := m.IssueForAccount("1001", "", "x@example.test", "bot", "web", ""); err == nil {
		t.Fatal("unknown account type must be rejected")
	}
}
