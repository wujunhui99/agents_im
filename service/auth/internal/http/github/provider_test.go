package github

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/github/githubtest"
)

func newProvider(t *testing.T, fake *githubtest.Server) *Provider {
	t.Helper()
	provider, err := NewProvider(Config{
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
		CompleteURL:  "https://app.example.test/c/auth/github/complete",
		AuthorizeURL: fake.AuthorizeURL(),
		TokenURL:     fake.TokenURL(),
		APIBaseURL:   fake.APIBaseURL(),
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	return provider
}

func newFake(t *testing.T) *githubtest.Server {
	t.Helper()
	fake := githubtest.New()
	fake.RedirectURL = "https://app.example.test/c/auth/github/complete"
	t.Cleanup(fake.Close)
	return fake
}

func TestAuthorizeURL(t *testing.T) {
	fake := newFake(t)
	// No endpoint overrides: the production authorization URL must be GitHub's.
	provider, err := NewProvider(Config{
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  fake.RedirectURL,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	target, err := provider.AuthorizeURL("state-value")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatalf("parse authorize url: %v", err)
	}
	if parsed.Scheme+"://"+parsed.Host+parsed.Path != "https://github.com/login/oauth/authorize" {
		t.Fatalf("authorize endpoint = %s", parsed.Redacted())
	}
	query := parsed.Query()
	if query.Get("client_id") != fake.ClientID {
		t.Fatalf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("redirect_uri") != fake.RedirectURL {
		t.Fatalf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if query.Get("scope") != "read:user user:email" {
		t.Fatalf("scope = %q", query.Get("scope"))
	}
	if query.Get("state") != "state-value" {
		t.Fatalf("state = %q", query.Get("state"))
	}
	if query.Get("allow_signup") != "true" {
		t.Fatalf("allow_signup = %q", query.Get("allow_signup"))
	}
	if strings.Contains(target, fake.ClientSecret) {
		t.Fatal("authorize URL must never contain the client secret")
	}
}

func TestExchangeAndUser(t *testing.T) {
	fake := newFake(t)
	fake.Emails = []githubtest.Email{
		{Email: "Secondary@Example.Test", Primary: false, Verified: true},
		{Email: "  OCTOCAT@Example.Test  ", Primary: true, Verified: true},
	}
	provider := newProvider(t, fake)

	accessToken, err := provider.Exchange(context.Background(), fake.Code)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if accessToken != fake.AccessToken {
		t.Fatalf("access token = %q", accessToken)
	}
	user, err := provider.User(context.Background(), accessToken)
	if err != nil {
		t.Fatalf("User: %v", err)
	}
	if user.Subject != fake.FormatUserID() {
		t.Fatalf("subject = %q, want %q", user.Subject, fake.FormatUserID())
	}
	if user.Email != "octocat@example.test" {
		t.Fatalf("email = %q, want the normalized primary verified address", user.Email)
	}
	if user.Name != fake.Name || user.Login != fake.Login || user.Picture != fake.AvatarURL {
		t.Fatalf("user = %+v", user)
	}
	if fake.Exchanges() != 1 {
		t.Fatalf("token exchanges = %d, want 1", fake.Exchanges())
	}
}

func TestCompleteURLFallback(t *testing.T) {
	fake := newFake(t)
	provider, err := NewProvider(Config{
		ClientID:     fake.ClientID,
		ClientSecret: fake.ClientSecret,
		RedirectURL:  "https://agtim.io/c/auth/github/complete",
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if got := provider.CompleteURL().String(); got != "https://agtim.io/c/auth/github/complete" {
		t.Fatalf("CompleteURL = %q", got)
	}
}

func TestUserRejectsUnverifiedPrimaryEmail(t *testing.T) {
	cases := map[string][]githubtest.Email{
		"unverified primary": {
			{Email: "octocat@example.test", Primary: true, Verified: false},
		},
		"verified secondary only": {
			{Email: "octocat@example.test", Primary: true, Verified: false},
			{Email: "other@example.test", Primary: false, Verified: true},
		},
		"no emails": {},
	}
	for name, emails := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFake(t)
			fake.Emails = emails
			provider := newProvider(t, fake)

			accessToken, err := provider.Exchange(context.Background(), fake.Code)
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if _, err := provider.User(context.Background(), accessToken); !errors.Is(err, ErrEmailUnverified) {
				t.Fatalf("User error = %v, want ErrEmailUnverified", err)
			}
		})
	}
}

func TestExchangeFailureDoesNotLeakSecretOrToken(t *testing.T) {
	fake := newFake(t)
	fake.Code = "a-different-code"
	provider := newProvider(t, fake)

	_, err := provider.Exchange(context.Background(), "wrong-code")
	if err == nil {
		t.Fatal("expected an exchange error")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
	for _, secret := range []string{fake.ClientSecret, fake.AccessToken} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks a secret: %v", err)
		}
	}
	if fake.Exchanges() != 0 {
		t.Fatalf("token exchanges = %d, want 0", fake.Exchanges())
	}
}

func TestUserRejectsBadTokenAndServerErrors(t *testing.T) {
	fake := newFake(t)
	provider := newProvider(t, fake)

	if _, err := provider.User(context.Background(), "wrong-token"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("bad token error = %v, want ErrUnavailable", err)
	}

	fake.UserStatus = 500
	if _, err := provider.User(context.Background(), fake.AccessToken); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("user status error = %v, want ErrUnavailable", err)
	}

	fake.UserStatus = 0
	fake.EmailsStatus = 500
	if _, err := provider.User(context.Background(), fake.AccessToken); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("emails status error = %v, want ErrUnavailable", err)
	}
}

func TestNewProviderValidation(t *testing.T) {
	base := Config{
		ClientID:     "id",
		ClientSecret: "secret",
		RedirectURL:  "https://app.example.test/auth/github/callback",
	}
	for name, mutate := range map[string]func(*Config){
		"missing client id":     func(c *Config) { c.ClientID = "" },
		"missing client secret": func(c *Config) { c.ClientSecret = "" },
		"missing redirect":      func(c *Config) { c.RedirectURL = "" },
		"relative redirect":     func(c *Config) { c.RedirectURL = "/c/auth/github/complete" },
		"relative complete":     func(c *Config) { c.CompleteURL = "/complete" },
		"relative api base":     func(c *Config) { c.APIBaseURL = "api.github.com" },
		"relative authorize":    func(c *Config) { c.AuthorizeURL = "github.com/authorize" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := base
			mutate(&cfg)
			if _, err := NewProvider(cfg); err == nil {
				t.Fatal("expected NewProvider to reject the config")
			}
		})
	}
}
