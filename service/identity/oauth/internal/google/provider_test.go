package google_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google/oidctest"
)

func newProvider(t *testing.T, fake *oidctest.Server) *google.Provider {
	t.Helper()
	provider, err := google.NewProvider(google.Config{
		Issuer:       fake.URL,
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	return provider
}

func newFake(t *testing.T) *oidctest.Server {
	t.Helper()
	fake, err := oidctest.New()
	if err != nil {
		t.Fatalf("oidctest.New: %v", err)
	}
	t.Cleanup(fake.Close)
	return fake
}

const testVerifier = "test-pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyz"

func TestExchangeVerifiesIDTokenAndReturnsClaims(t *testing.T) {
	fake := newFake(t)
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "test-nonce"
	fake.Claims.Email = "Alice@Example.Test"
	fake.Claims.Name = "Alice"

	claims, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if claims.Subject != fake.Claims.Subject || claims.Email != "alice@example.test" {
		t.Fatalf("claims = %+v", claims)
	}
	if !claims.EmailVerified || claims.Name != "Alice" {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestExchangeRejectsNonceMismatch(t *testing.T) {
	fake := newFake(t)
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "different-nonce"

	_, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if !errors.Is(err, google.ErrInvalidIDToken) {
		t.Fatalf("err = %v, want ErrInvalidIDToken", err)
	}
}

func TestExchangeRejectsUnverifiedEmail(t *testing.T) {
	fake := newFake(t)
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "test-nonce"
	fake.Claims.EmailVerified = boolPtr(false)

	_, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if !errors.Is(err, google.ErrEmailUnverified) {
		t.Fatalf("err = %v, want ErrEmailUnverified", err)
	}
}

func TestExchangeRejectsExpiredToken(t *testing.T) {
	fake := newFake(t)
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "test-nonce"
	fake.Claims.ExpiresAt = time.Now().Add(-2 * time.Minute)

	_, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if !errors.Is(err, google.ErrInvalidIDToken) {
		t.Fatalf("err = %v, want ErrInvalidIDToken", err)
	}
}

func TestExchangeAcceptsLegacyGoogleIssuerSpelling(t *testing.T) {
	fake := newFake(t)
	fake.DiscoveryIssuer = "https://accounts.google.com"
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "test-nonce"
	fake.Claims.Issuer = "accounts.google.com"

	provider, err := google.NewProvider(google.Config{
		Issuer:       "https://accounts.google.com",
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
		DiscoveryURL: fake.URL + "/.well-known/openid-configuration",
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	claims, err := provider.Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if err != nil {
		t.Fatalf("legacy Google issuer must be accepted: %v", err)
	}
	if claims.Email != "alice@example.test" {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestExchangeRejectsWrongAudienceAndIssuer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*oidctest.Server)
	}{
		{"audience", func(f *oidctest.Server) { f.Claims.Audience = "someone-else" }},
		{"issuer", func(f *oidctest.Server) { f.Claims.Issuer = "https://evil.example" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFake(t)
			fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
			fake.Claims.Nonce = "test-nonce"
			tc.mutate(fake)

			_, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
			if !errors.Is(err, google.ErrInvalidIDToken) {
				t.Fatalf("err = %v, want ErrInvalidIDToken", err)
			}
		})
	}
}

func TestExchangeRejectsTamperedSignature(t *testing.T) {
	fake := newFake(t)
	provider := newProvider(t, fake)

	raw, err := fake.IssueIDToken(oidctest.TokenClaims{Nonce: "test-nonce"})
	if err != nil {
		t.Fatalf("IssueIDToken: %v", err)
	}
	parts := strings.Split(raw, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatalf("decode payload json: %v", err)
	}
	body["sub"] = "attacker-subject"
	tampered, _ := json.Marshal(body)
	parts[1] = base64.RawURLEncoding.EncodeToString(tampered)

	if _, err := provider.VerifyIDToken(context.Background(), strings.Join(parts, "."), "test-nonce"); !errors.Is(err, google.ErrInvalidIDToken) {
		t.Fatalf("err = %v, want ErrInvalidIDToken", err)
	}
}

func TestExchangeRejectsUnknownSigningKey(t *testing.T) {
	fake := newFake(t)
	fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
	fake.Claims.Nonce = "test-nonce"
	fake.Claims.KeyID = "rotated-away-key"

	_, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "test-nonce")
	if !errors.Is(err, google.ErrInvalidIDToken) {
		t.Fatalf("err = %v, want ErrInvalidIDToken", err)
	}
}

func TestExchangeUnavailableOnProviderFailureOrBadPKCE(t *testing.T) {
	t.Run("token endpoint 500", func(t *testing.T) {
		fake := newFake(t)
		fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
		fake.TokenStatus = 500
		if _, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, testVerifier, "nonce"); !errors.Is(err, google.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
	t.Run("wrong pkce verifier", func(t *testing.T) {
		fake := newFake(t)
		fake.CodeChallenge = oidctest.CodeChallengeFor(testVerifier)
		if _, err := newProvider(t, fake).Exchange(context.Background(), fake.Code, "wrong-verifier", "nonce"); !errors.Is(err, google.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
}

func TestAuthorizationURLUsesDiscoveryAndPKCEParams(t *testing.T) {
	fake := newFake(t)
	provider := newProvider(t, fake)

	raw, err := provider.AuthorizationURL(context.Background(), "state-1", "nonce-1", "challenge-1")
	if err != nil {
		t.Fatalf("AuthorizationURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if parsed.Path != "/authorize" {
		t.Fatalf("path = %q, want /authorize", parsed.Path)
	}
	query := parsed.Query()
	want := map[string]string{
		"client_id":             fake.ClientID,
		"redirect_uri":          fake.RedirectURL,
		"response_type":         "code",
		"scope":                 "openid email profile",
		"state":                 "state-1",
		"nonce":                 "nonce-1",
		"code_challenge":        "challenge-1",
		"code_challenge_method": "S256",
		"access_type":           "online",
		"prompt":                "select_account",
	}
	for key, value := range want {
		if got := query.Get(key); got != value {
			t.Fatalf("%s = %q, want %q", key, got, value)
		}
	}
}

func TestNewProviderRejectsMissingConfig(t *testing.T) {
	if _, err := google.NewProvider(google.Config{}); err == nil {
		t.Fatal("NewProvider must reject an empty config")
	}
}

func boolPtr(v bool) *bool { return &v }
