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
		Audience: "https://agtim.io",
		Scope:    "mcp:message.read mcp:message.write",
		Issuer:   "https://agtim.io",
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
	if claims.ClientID != claims.UserID || claims.Audience != "https://agtim.io" {
		t.Fatalf("client/audience claims = %+v", claims)
	}
	if claims.Scope != "mcp:message.read mcp:message.write" || claims.Issuer != "https://agtim.io" {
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
		"aud":       "https://agtim.io",
		"scope":     "mcp:message.read mcp:message.write",
		"iss":       "https://agtim.io",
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

func TestIssueOAuthAccessTokenHumanSubjectKind(t *testing.T) {
	m := NewHMACTokenManager("secret", 24*time.Hour)
	params := oauthParams()
	params.Subject = "hum_AAAAAAAAAAAAAAAAAAAAAA"
	params.ClientID = "mcp_mail_client"
	params.Scope = "mcp:mail.read mcp:mail.write"
	params.AccountType = "human"
	params.ActSubject = ""
	raw, claims, err := m.IssueOAuthAccessToken(params)
	if err != nil {
		t.Fatalf("IssueOAuthAccessToken human: %v", err)
	}
	if claims.Kind() != "human" || claims.UserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" || claims.PublicUserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("human claims = %+v", claims)
	}
	parts := strings.Split(raw, ".")
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for key, want := range map[string]any{
		"sub":       "hum_AAAAAAAAAAAAAAAAAAAAAA",
		"uid":       "hum_AAAAAAAAAAAAAAAAAAAAAA",
		"typ":       "human",
		"client_id": "mcp_mail_client",
		"scope":     "mcp:mail.read mcp:mail.write",
	} {
		if payload[key] != want {
			t.Fatalf("claim %s = %v, want %v", key, payload[key], want)
		}
	}
	if _, ok := payload["act"]; ok {
		t.Fatalf("human token must not carry act: %v", payload)
	}
	parsed, err := m.Parse(raw)
	if err != nil || parsed.Kind() != "human" || parsed.PublicUserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("parsed human claims = %+v err=%v", parsed, err)
	}

	bad := oauthParams()
	bad.AccountType = "service"
	if _, _, err := m.IssueOAuthAccessToken(bad); err == nil {
		t.Fatal("unknown account type must be rejected")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeInvalidArgument {
		t.Fatalf("unknown account type error = %v", err)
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

func TestIssueOAuthAccessTokenCarriesActClaimWhenPresent(t *testing.T) {
	m := NewHMACTokenManager("secret", 24*time.Hour)
	params := oauthParams()
	params.ActSubject = "hum_AAAAAAAAAAAAAAAAAAAAAA"
	raw, claims, err := m.IssueOAuthAccessToken(params)
	if err != nil {
		t.Fatalf("IssueOAuthAccessToken: %v", err)
	}
	if claims.ActSubject != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("claims act = %q", claims.ActSubject)
	}

	parts := strings.Split(raw, ".")
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var payload struct {
		Sub string `json:"sub"`
		Act *struct {
			Sub string `json:"sub"`
		} `json:"act"`
	}
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Sub != "agt_AAAAAAAAAAAAAAAAAAAAAA" || payload.Act == nil || payload.Act.Sub != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("payload sub/act = %+v", payload)
	}

	parsed, err := m.Parse(raw)
	if err != nil || parsed.ActSubject != "hum_AAAAAAAAAAAAAAAAAAAAAA" || parsed.Kind() != "agent" {
		t.Fatalf("parsed = %+v err=%v", parsed, err)
	}
}

func TestIssueOAuthAccessTokenOmitsActClaimWhenEmpty(t *testing.T) {
	m := NewHMACTokenManager("secret", time.Hour)
	raw, _, err := m.IssueOAuthAccessToken(oauthParams())
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	parts := strings.Split(raw, ".")
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, ok := payload["act"]; ok {
		t.Fatalf("act must be omitted when there is no acting human: %+v", payload)
	}
}
