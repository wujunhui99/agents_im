package token

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

func oauthParams() OAuthAccessTokenParams {
	return OAuthAccessTokenParams{
		Subject:  "agt_AAAAAAAAAAAAAAAAAAAAAA",
		ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Audience: "https://mcp.agtim.xyz",
		Scope:    "mcp:message.read mcp:message.write",
		Issuer:   "https://agtim.xyz",
		Email:    "agent@example.test",
		TTL:      time.Hour,
	}
}

func TestIssueOAuthAccessTokenCarriesAgentClaims(t *testing.T) {
	m := NewHMACTokenManager("secret", 24*time.Hour)
	raw, claims, err := m.IssueOAuthAccessToken(oauthParams())
	if err != nil {
		t.Fatalf("IssueOAuthAccessToken: %v", err)
	}
	if claims.UserID != "agt_AAAAAAAAAAAAAAAAAAAAAA" || claims.Kind() != "agent" {
		t.Fatalf("claims = %+v", claims)
	}
	if claims.ClientID != claims.UserID || claims.Audience != "https://mcp.agtim.xyz" {
		t.Fatalf("client/audience claims = %+v", claims)
	}
	if claims.Scope != "mcp:message.read mcp:message.write" || claims.Issuer != "https://agtim.xyz" {
		t.Fatalf("scope/issuer claims = %+v", claims)
	}
	if got := claims.ExpiresAt.Sub(claims.IssuedAt); got != time.Hour {
		t.Fatalf("ttl = %v, want 1h", got)
	}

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
	for key, want := range map[string]any{
		"sub":       "agt_AAAAAAAAAAAAAAAAAAAAAA",
		"typ":       "agent",
		"client_id": "agt_AAAAAAAAAAAAAAAAAAAAAA",
		"aud":       "https://mcp.agtim.xyz",
		"scope":     "mcp:message.read mcp:message.write",
		"iss":       "https://agtim.xyz",
	} {
		if payload[key] != want {
			t.Fatalf("claim %s = %v, want %v", key, payload[key], want)
		}
	}

	parsed, err := m.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.ClientID != claims.ClientID || parsed.Audience != claims.Audience || parsed.Scope != claims.Scope {
		t.Fatalf("parsed oauth claims = %+v", parsed)
	}
}

func TestIssueOAuthAccessTokenRejectsIncompleteParams(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	cases := map[string]func(*OAuthAccessTokenParams){
		"missing subject":  func(p *OAuthAccessTokenParams) { p.Subject = " " },
		"missing client":   func(p *OAuthAccessTokenParams) { p.ClientID = "" },
		"missing audience": func(p *OAuthAccessTokenParams) { p.Audience = "" },
	}
	for name, mutate := range cases {
		params := oauthParams()
		mutate(&params)
		if _, _, err := m.IssueOAuthAccessToken(params); err == nil {
			t.Fatalf("%s: expected error", name)
		} else if appErr := apperror.From(err); appErr.Code != apperror.CodeInvalidArgument {
			t.Fatalf("%s: code = %v, want invalid argument", name, appErr.Code)
		}
	}
}

func TestOAuthAccessTokenExpires(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	now := time.Now().UTC()
	m.now = func() time.Time { return now }
	params := oauthParams()
	params.TTL = time.Minute
	raw, _, err := m.IssueOAuthAccessToken(params)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := m.Validate(raw); err != nil {
		t.Fatalf("fresh token must validate: %v", err)
	}
	m.now = func() time.Time { return now.Add(2 * time.Minute) }
	if _, err := m.Validate(raw); err == nil {
		t.Fatal("expired token must be rejected")
	}
}
