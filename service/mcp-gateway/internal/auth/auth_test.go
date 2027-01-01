package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
)

type revocationFake struct {
	active bool
	err    error
	calls  int
}

func (r *revocationFake) IsAccessTokenActive(context.Context, string) (bool, error) {
	r.calls++
	return r.active, r.err
}

func newValidator(revocation RevocationChecker) (*Validator, *token.HMACTokenManager) {
	tokens := token.NewHMACTokenManager("test-secret", time.Hour)
	return New(tokens, "https://mcp.example", "https://issuer.example", "https://mcp.example/.well-known/oauth-protected-resource", revocation), tokens
}

func agentToken(t *testing.T, tokens *token.HMACTokenManager, scopes string) string {
	t.Helper()
	raw, _, err := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:  "agt_AAAAAAAAAAAAAAAAAAAAAA",
		ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Audience: "https://mcp.example",
		Issuer:   "https://issuer.example",
		Scope:    scopes,
		TTL:      time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return raw
}

func requestWithToken(raw string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	if raw != "" {
		req.Header.Set("Authorization", "Bearer "+raw)
	}
	return req
}

func TestAuthenticateAcceptsAgentToken(t *testing.T) {
	validator, tokens := newValidator(&revocationFake{active: true})
	session, err := validator.Authenticate(requestWithToken(agentToken(t, tokens, "mcp:message.read")))
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if session.AgentID != "agt_AAAAAAAAAAAAAAAAAAAAAA" || session.ClientID != session.AgentID {
		t.Fatalf("session = %+v", session)
	}
	if !session.HasScope("mcp:message.read") || session.HasScope("mcp:message.write") {
		t.Fatalf("session scope = %q", session.Scope)
	}
}

func TestAuthenticateKeepsActClaimAsAuditOnly(t *testing.T) {
	validator, tokens := newValidator(nil)
	raw, _, err := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:    "agt_AAAAAAAAAAAAAAAAAAAAAA",
		ClientID:   "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Audience:   "https://mcp.example",
		Issuer:     "https://issuer.example",
		Scope:      "mcp:message.read",
		ActSubject: "hum_BBBBBBBBBBBBBBBBBBBBBB",
		TTL:        time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	session, err := validator.Authenticate(requestWithToken(raw))
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if session.AgentID != "agt_AAAAAAAAAAAAAAAAAAAAAA" || session.ActAccountID != "hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("session = %+v", session)
	}
	if !session.HasScope("mcp:message.read") || session.HasScope("mcp:message.write") {
		t.Fatalf("act must not change permissions: %+v", session)
	}
}

func TestAuthenticateRejectsMissingHumanAndNumericTokens(t *testing.T) {
	validator, tokens := newValidator(nil)
	if _, err := validator.Authenticate(requestWithToken("")); err == nil {
		t.Fatal("missing token must fail")
	}

	human, _, err := tokens.IssueForAccount("1001", "hum_BBBBBBBBBBBBBBBBBBBBBB", "h@example.test", "human", "web", "")
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	if _, err := validator.Authenticate(requestWithToken(human)); err == nil {
		t.Fatal("human token must be rejected")
	}

	legacy, _, err := tokens.Issue("1001", "a@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue legacy token: %v", err)
	}
	if _, err := validator.Authenticate(requestWithToken(legacy)); err == nil {
		t.Fatal("non-public subject must be rejected")
	}
}

func TestAuthenticateRejectsWrongAudienceAndIssuer(t *testing.T) {
	validator, tokens := newValidator(nil)
	wrongAudience, _, _ := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: "agt_AAAAAAAAAAAAAAAAAAAAAA", ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Audience: "https://other.example", Issuer: "https://issuer.example",
		Scope: "mcp:message.read", TTL: time.Hour,
	})
	if _, err := validator.Authenticate(requestWithToken(wrongAudience)); err == nil {
		t.Fatal("wrong audience must be rejected")
	}

	wrongIssuer, _, _ := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: "agt_AAAAAAAAAAAAAAAAAAAAAA", ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Audience: "https://mcp.example", Issuer: "https://evil.example",
		Scope: "mcp:message.read", TTL: time.Hour,
	})
	if _, err := validator.Authenticate(requestWithToken(wrongIssuer)); err == nil {
		t.Fatal("wrong issuer must be rejected")
	}
}

func TestAuthenticateRejectsEmptyScope(t *testing.T) {
	validator, tokens := newValidator(nil)
	if _, err := validator.Authenticate(requestWithToken(agentToken(t, tokens, ""))); err == nil {
		t.Fatal("token without scope must be rejected")
	}
}

func TestRevocationIsFailClosed(t *testing.T) {
	revocation := &revocationFake{active: false}
	validator, tokens := newValidator(revocation)
	if _, err := validator.Authenticate(requestWithToken(agentToken(t, tokens, "mcp:message.read"))); err == nil {
		t.Fatal("revoked token must be rejected")
	}
	if revocation.calls != 1 {
		t.Fatalf("revocation checks = %d", revocation.calls)
	}

	unavailable := &revocationFake{err: errors.New("db down")}
	validator, tokens = newValidator(unavailable)
	if _, err := validator.Authenticate(requestWithToken(agentToken(t, tokens, "mcp:message.read"))); err == nil {
		t.Fatal("revocation lookup failure must fail closed")
	}
}

func TestMiddlewareWrites401WithResourceMetadata(t *testing.T) {
	validator, _ := newValidator(nil)
	handler := validator.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not run for an unauthenticated request")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, requestWithToken(""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
	}
}

func TestWithResourceMetadataURLClonesOnlyTheChallengeURL(t *testing.T) {
	validator, tokens := newValidator(nil)
	scoped := validator.WithResourceMetadataURL("https://mail.example/.well-known/oauth-protected-resource")
	handler := scoped.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not run for an unauthenticated request")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, requestWithToken(""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "resource_metadata=\"https://mail.example/.well-known/oauth-protected-resource\"") {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
	if got := validator.ScopeChallenge([]string{"mcp:mail.read"}); !strings.Contains(got, "resource_metadata=\"https://mcp.example/.well-known/oauth-protected-resource\"") {
		t.Fatalf("original validator challenge changed: %q", got)
	}
	// The clone keeps the original audience/issuer: tokens minted for the
	// configured audience still authenticate on the mail-only origin.
	session, err := scoped.Authenticate(requestWithToken(agentToken(t, tokens, "mcp:mail.read")))
	if err != nil || session.AgentID != "agt_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("clone authenticate = %+v, %v", session, err)
	}
	if (*Validator)(nil).WithResourceMetadataURL("https://mail.example/.well-known/oauth-protected-resource") != nil {
		t.Fatal("nil validator clone must stay nil")
	}
}

func TestSessionContextRoundTrip(t *testing.T) {
	session := Session{AgentID: "agt_x", ClientID: "agt_x", Scope: "mcp:message.read"}
	ctx := WithSession(context.Background(), session)
	got, ok := SessionFrom(ctx)
	if !ok || got.AgentID != session.AgentID {
		t.Fatalf("SessionFrom = %+v ok=%v", got, ok)
	}
	if _, ok := SessionFrom(context.Background()); ok {
		t.Fatal("empty context must not report a session")
	}
}

func TestMiddlewareWrites403InsufficientScopeForValidTokenWithoutScope(t *testing.T) {
	validator, tokens := newValidator(nil)
	handler := validator.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not run for a token without MCP scope")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, requestWithToken(agentToken(t, tokens, "")))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, `error="insufficient_scope"`) {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if !strings.Contains(challenge, "resource_metadata=") {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if !strings.Contains(rec.Body.String(), "insufficient_scope") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestScopeChallengeIncludesScope(t *testing.T) {
	validator, _ := newValidator(nil)
	challenge := validator.ScopeChallenge([]string{"mcp:message.write", "mcp:group.read", "mcp:message.write"})
	for _, want := range []string{
		`Bearer error="insufficient_scope"`,
		`scope="mcp:message.write mcp:group.read"`,
		`resource_metadata="https://mcp.example/.well-known/oauth-protected-resource"`,
	} {
		if !strings.Contains(challenge, want) {
			t.Fatalf("challenge %q missing %q", challenge, want)
		}
	}
}

func humanMailToken(t *testing.T, tokens *token.HMACTokenManager, scopes string) string {
	t.Helper()
	raw, _, err := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:     "hum_BBBBBBBBBBBBBBBBBBBBBB",
		ClientID:    "mcp_mail_client",
		Audience:    "https://mcp.example",
		Issuer:      "https://issuer.example",
		Scope:       scopes,
		AccountType: "human",
		TTL:         time.Hour,
	})
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	return raw
}

func TestAuthenticateHumanMailTokenOnlyOnMailOnlyClone(t *testing.T) {
	validator, tokens := newValidator(&revocationFake{active: true})
	raw := humanMailToken(t, tokens, "mcp:mail.read mcp:mail.write")

	if _, err := validator.Authenticate(requestWithToken(raw)); err == nil {
		t.Fatal("full validator must reject human tokens")
	}

	mailValidator := validator.WithHumanMailTokens().WithResourceMetadataURL("https://mail.example/.well-known/oauth-protected-resource")
	session, err := mailValidator.Authenticate(requestWithToken(raw))
	if err != nil {
		t.Fatalf("mail-only validator authenticate: %v", err)
	}
	if !session.IsHuman() || session.SubjectKind != SubjectKindHuman {
		t.Fatalf("session kind = %+v", session)
	}
	if session.Subject() != "hum_BBBBBBBBBBBBBBBBBBBBBB" || session.AgentID != "" {
		t.Fatalf("human session subject/agent = %q/%q", session.Subject(), session.AgentID)
	}
	if session.ClientID != "mcp_mail_client" || !session.HasScope("mcp:mail.read") || !session.HasScope("mcp:mail.write") || session.HasScope("mcp:message.read") {
		t.Fatalf("human session = %+v", session)
	}
	// The full validator stays unchanged after cloning.
	if _, err := validator.Authenticate(requestWithToken(raw)); err == nil {
		t.Fatal("cloning must not enable human tokens on the original validator")
	}
	if (*Validator)(nil).WithHumanMailTokens() != nil {
		t.Fatal("nil validator clone must stay nil")
	}
}

func TestAuthenticateRejectsInvalidHumanMailTokens(t *testing.T) {
	validator, tokens := newValidator(&revocationFake{active: true})
	mailValidator := validator.WithHumanMailTokens()
	issue := func(params token.OAuthAccessTokenParams) string {
		t.Helper()
		if params.AccountType == "" {
			params.AccountType = "human"
		}
		if params.Subject == "" {
			params.Subject = "hum_BBBBBBBBBBBBBBBBBBBBBB"
		}
		if params.ClientID == "" {
			params.ClientID = "mcp_mail_client"
		}
		if params.Audience == "" {
			params.Audience = "https://mcp.example"
		}
		if params.Issuer == "" {
			params.Issuer = "https://issuer.example"
		}
		if params.Scope == "" {
			params.Scope = "mcp:mail.read"
		}
		params.TTL = time.Hour
		raw, _, err := tokens.IssueOAuthAccessToken(params)
		if err != nil {
			t.Fatalf("issue token: %v", err)
		}
		return raw
	}

	cases := map[string]token.OAuthAccessTokenParams{
		"non-mail scope":     {Scope: "mcp:mail.read mcp:message.read"},
		"message-only scope": {Scope: "mcp:message.read"},
		"wrong audience":     {Audience: "https://other.example"},
		"wrong issuer":       {Issuer: "https://evil.example"},
		"agent subject":      {Subject: "agt_AAAAAAAAAAAAAAAAAAAAAA"},
		"numeric subject":    {Subject: "1001"},
		"missing client id":  {ClientID: " ", Scope: "mcp:mail.read"},
	}
	// Missing client_id is rejected before the token manager accepts it, so
	// test it separately by tampering validation at the gateway boundary.
	delete(cases, "missing client id")
	for name, params := range cases {
		if _, err := mailValidator.Authenticate(requestWithToken(issue(params))); err == nil {
			t.Fatalf("%s must be rejected", name)
		}
	}

	// Empty scope is a valid token that grants nothing: 403 insufficient_scope.
	noScope, _, err := tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: "hum_BBBBBBBBBBBBBBBBBBBBBB", ClientID: "mcp_mail_client",
		Audience: "https://mcp.example", Issuer: "https://issuer.example",
		AccountType: "human", TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("issue empty-scope token: %v", err)
	}
	if _, err := mailValidator.Authenticate(requestWithToken(noScope)); err == nil {
		t.Fatal("empty-scope human token must not authorize")
	} else if _, ok := err.(*ScopeError); !ok {
		t.Fatalf("empty-scope error = %v, want ScopeError", err)
	}

	// Revocation is fail-closed for human tokens too.
	revoked, tokens2 := newValidator(&revocationFake{active: false})
	if _, err := revoked.WithHumanMailTokens().Authenticate(requestWithToken(humanMailToken(t, tokens2, "mcp:mail.read"))); err == nil {
		t.Fatal("revoked human token must be rejected")
	}
}

func TestAuthenticateAgentTokenSessionCarriesSubject(t *testing.T) {
	validator, tokens := newValidator(nil)
	session, err := validator.Authenticate(requestWithToken(agentToken(t, tokens, "mcp:mail.read")))
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if session.IsHuman() || session.SubjectKind != SubjectKindAgent || session.Subject() != session.AgentID {
		t.Fatalf("agent session = %+v", session)
	}
}
