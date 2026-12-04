package token

import (
	"encoding/base64"
	"testing"
	"time"
)

func encodeRaw(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func TestIssueProducesUniqueJTIAndRoundTripsDeviceClaims(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)

	raw1, c1, err := m.Issue("usr_1", "alice@example.test", "web", "1.2.3.4")
	if err != nil {
		t.Fatalf("issue 1: %v", err)
	}
	_, c2, err := m.Issue("usr_1", "alice@example.test", "web", "1.2.3.4")
	if err != nil {
		t.Fatalf("issue 2: %v", err)
	}
	if c1.JTI == "" || c1.JTI == c2.JTI {
		t.Fatalf("jti must be present and unique per issue: %q vs %q", c1.JTI, c2.JTI)
	}

	parsed, err := m.Validate(raw1)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if parsed.UserID != "usr_1" || parsed.Email != "alice@example.test" {
		t.Fatalf("unexpected subject/email: %+v", parsed)
	}
	if parsed.JTI != c1.JTI || parsed.Device != "web" || parsed.LoginIP != "1.2.3.4" {
		t.Fatalf("device claims did not round-trip: %+v", parsed)
	}
}

func TestParseRejectsTamperedSignature(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	raw, _, err := m.Issue("usr_1", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := NewHMACTokenManager("other-secret", time.Hour).Parse(raw); err == nil {
		t.Fatal("expected signature mismatch to be rejected")
	}
}

func TestParseAcceptsLegacyTokenWithoutEmail(t *testing.T) {
	// 旧 token（只含已废弃的 identifier claim、没有 email）在过期前必须继续可用：
	// 鉴权只依赖 sub/exp，标识符 claim 缺失不应让老会话立即失效。
	m := NewHMACTokenManager("secret", time.Hour)
	now := time.Now().UTC()
	header, err := encodeJSON(tokenHeader{Algorithm: "HS256", Type: "JWT"})
	if err != nil {
		t.Fatalf("encode header: %v", err)
	}
	payload, err := encodeJSON(map[string]any{
		"sub":        "usr_legacy",
		"user_id":    "usr_legacy",
		"identifier": "legacy_name",
		"jti":        "legacy-jti",
		"iat":        now.Unix(),
		"exp":        now.Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	signingInput := header + "." + payload
	raw := signingInput + "." + encodeRaw(sign(signingInput, m.secret))
	parsed, err := m.Validate(raw)
	if err != nil {
		t.Fatalf("legacy token should validate: %v", err)
	}
	if parsed.UserID != "usr_legacy" || parsed.Email != "" || parsed.JTI != "legacy-jti" {
		t.Fatalf("unexpected legacy claims: %+v", parsed)
	}
}

func TestIssueWithPublicIDKeepsSubInternalAndAddsUID(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	raw, claims, err := m.IssueWithPublicID("121951902360403968", "hum_AAAAAAAAAAAAAAAAAAAAAA", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if claims.UserID != "121951902360403968" || claims.PublicUserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("issue claims = %+v", claims)
	}
	parsed, err := m.Validate(raw)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if parsed.UserID != "121951902360403968" {
		t.Fatalf("sub = %q, must stay internal", parsed.UserID)
	}
	if parsed.PublicUserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("uid = %q, want public id", parsed.PublicUserID)
	}
}

func TestLegacyTokenWithoutUIDParsesWithEmptyPublicID(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	raw, _, err := m.Issue("usr_legacy", "legacy@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	parsed, err := m.Validate(raw)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if parsed.PublicUserID != "" {
		t.Fatalf("legacy token uid = %q, want empty", parsed.PublicUserID)
	}
}
