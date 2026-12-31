// Package github implements the relying-party side of GitHub's OAuth 2.0
// authorization-code flow for human accounts.
//
// It is deliberately not OIDC: GitHub has no ID token or discovery document.
// The authorization code is exchanged for an access token, then the user
// profile and the verified primary email are read from the REST API. Tests
// point the three endpoints at an httptest server.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAuthorizeURL is GitHub's OAuth authorization endpoint.
	DefaultAuthorizeURL = "https://github.com/login/oauth/authorize"
	// DefaultTokenURL is GitHub's OAuth access-token endpoint.
	DefaultTokenURL = "https://github.com/login/oauth/access_token"
	// DefaultAPIBaseURL is the GitHub REST API base.
	DefaultAPIBaseURL = "https://api.github.com"
	// Scope asks only for the account's email addresses; the user profile is
	// readable with any token, and no repository scope is needed to log in.
	Scope = "read:user user:email"

	maxBodyBytes = 1 << 20
)

// Errors are sentinels so the HTTP layer can map provider failures to stable
// user-facing error codes without leaking GitHub error text.
var (
	ErrUnavailable     = errors.New("github oauth provider unavailable")
	ErrEmailUnverified = errors.New("github account has no verified primary email")
	ErrInvalidUser     = errors.New("github user response is invalid")
)

// Config is the provider configuration. The URL fields default to GitHub and
// exist so tests (and self-hosted GitHub Enterprise) can override them.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// CompleteURL is the SPA completion page that receives the provider
	// redirect and posts the code to the exchange endpoint.
	CompleteURL  string
	AuthorizeURL string
	TokenURL     string
	APIBaseURL   string
	HTTPClient   *http.Client
}

// Provider is a concurrency-safe GitHub OAuth relying party. It keeps no mutable
// state: every login performs its own token exchange and API reads.
type Provider struct {
	clientID     string
	clientSecret string
	redirectURL  string
	completeURL  *url.URL
	authorizeURL string
	tokenURL     string
	apiBaseURL   string
	httpClient   *http.Client
}

// User is the verified identity the login flow needs.
type User struct {
	// Subject is the immutable GitHub numeric user id as a decimal string.
	Subject string
	Login   string
	Name    string
	Email   string
	Picture string
}

// NewProvider validates cfg and returns a provider. GitHub login configuration
// is optional at the service level; callers decide when to construct it.
func NewProvider(cfg Config) (*Provider, error) {
	clientID := strings.TrimSpace(cfg.ClientID)
	clientSecret := strings.TrimSpace(cfg.ClientSecret)
	redirectURL := strings.TrimSpace(cfg.RedirectURL)
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("github: ClientID and ClientSecret are required")
	}
	if redirectURL == "" {
		return nil, errors.New("github: RedirectURL is required")
	}
	if _, err := url.ParseRequestURI(redirectURL); err != nil {
		return nil, fmt.Errorf("github: RedirectURL is invalid: %w", err)
	}
	completeURL, err := parseCompleteURL(cfg.CompleteURL, redirectURL)
	if err != nil {
		return nil, err
	}
	authorizeURL, err := absoluteURL(cfg.AuthorizeURL, DefaultAuthorizeURL)
	if err != nil {
		return nil, fmt.Errorf("github: AuthorizeURL is invalid: %w", err)
	}
	tokenURL, err := absoluteURL(cfg.TokenURL, DefaultTokenURL)
	if err != nil {
		return nil, fmt.Errorf("github: TokenURL is invalid: %w", err)
	}
	apiBaseURL, err := absoluteURL(cfg.APIBaseURL, DefaultAPIBaseURL)
	if err != nil {
		return nil, fmt.Errorf("github: APIBaseURL is invalid: %w", err)
	}
	apiBaseURL = strings.TrimRight(apiBaseURL, "/")
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Provider{
		clientID:     clientID,
		clientSecret: clientSecret,
		redirectURL:  redirectURL,
		completeURL:  completeURL,
		authorizeURL: authorizeURL,
		tokenURL:     tokenURL,
		apiBaseURL:   apiBaseURL,
		httpClient:   client,
	}, nil
}

// AuthorizeURL builds the GitHub authorization redirect for one login attempt.
// PKCE is not used because GitHub OAuth Apps do not require it for a
// confidential, server-side client; the one-time state (Redis + HttpOnly
// cookie) is the CSRF control.
func (p *Provider) AuthorizeURL(state string) (string, error) {
	endpoint, err := url.Parse(p.authorizeURL)
	if err != nil || !endpoint.IsAbs() {
		return "", fmt.Errorf("%w: authorization endpoint is not absolute", ErrUnavailable)
	}
	query := endpoint.Query()
	query.Set("client_id", p.clientID)
	query.Set("redirect_uri", p.redirectURL)
	query.Set("scope", Scope)
	query.Set("state", state)
	query.Set("allow_signup", "true")
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// CompleteURL is the SPA page that receives the one-time login code.
func (p *Provider) CompleteURL() *url.URL {
	if p == nil || p.completeURL == nil {
		return nil
	}
	clone := *p.completeURL
	return &clone
}

// Exchange trades the one-time authorization code for an access token. The
// client secret never leaves the server and is never included in an error.
func (p *Provider) Exchange(ctx context.Context, code string) (string, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 512 {
		return "", fmt.Errorf("%w: authorization code is required", ErrInvalidUser)
	}
	form := url.Values{
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"code":          {code},
		"redirect_uri":  {p.redirectURL},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: build token request: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: token endpoint: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return "", fmt.Errorf("%w: read token response: %v", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: token endpoint status %d", ErrUnavailable, resp.StatusCode)
	}
	var tokenResponse struct {
		AccessToken      string `json:"access_token"`
		TokenType        string `json:"token_type"`
		Scope            string `json:"scope"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tokenResponse); err != nil {
		return "", fmt.Errorf("%w: decode token response: %v", ErrUnavailable, err)
	}
	if tokenResponse.Error != "" {
		// GitHub documents error/error_description as short identifiers; bound
		// them so a hostile/broken response cannot flood logs.
		return "", fmt.Errorf("%w: token endpoint error %q", ErrUnavailable,
			truncate(tokenResponse.Error, 100))
	}
	accessToken := strings.TrimSpace(tokenResponse.AccessToken)
	if accessToken == "" {
		return "", fmt.Errorf("%w: token endpoint returned no access_token", ErrUnavailable)
	}
	return accessToken, nil
}

// User reads the GitHub profile and requires a primary, verified email. A
// token without such an email is rejected instead of falling back to an
// unverified address, so account linking can never trust an unverified email.
func (p *Provider) User(ctx context.Context, accessToken string) (*User, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, fmt.Errorf("%w: access token is required", ErrInvalidUser)
	}
	var profile struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := p.getJSON(ctx, p.apiBaseURL+"/user", accessToken, &profile); err != nil {
		return nil, err
	}
	if profile.ID <= 0 || strings.TrimSpace(profile.Login) == "" {
		return nil, fmt.Errorf("%w: user id or login is missing", ErrInvalidUser)
	}

	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := p.getJSON(ctx, p.apiBaseURL+"/user/emails", accessToken, &emails); err != nil {
		return nil, err
	}
	email := ""
	for _, candidate := range emails {
		if !candidate.Primary || !candidate.Verified {
			continue
		}
		normalized := strings.ToLower(strings.TrimSpace(candidate.Email))
		if normalized == "" || !strings.Contains(normalized, "@") {
			continue
		}
		email = normalized
		break
	}
	if email == "" {
		return nil, ErrEmailUnverified
	}
	return &User{
		Subject: strconv.FormatInt(profile.ID, 10),
		Login:   strings.TrimSpace(profile.Login),
		Name:    strings.TrimSpace(profile.Name),
		Email:   email,
		Picture: strings.TrimSpace(profile.AvatarURL),
	}, nil
}

func (p *Provider) getJSON(ctx context.Context, endpoint, accessToken string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	// GitHub rejects API requests without a User-Agent.
	req.Header.Set("User-Agent", "agents-im-oauth")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: fetch %s: %v", ErrUnavailable, endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return fmt.Errorf("%w: read %s: %v", ErrUnavailable, endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return fmt.Errorf("%w: %s returned status %d: %s", ErrUnavailable, endpoint, resp.StatusCode, snippet)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrUnavailable, endpoint, err)
	}
	return nil
}

func parseCompleteURL(raw, redirectURL string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		parsed, err := url.Parse(redirectURL)
		if err != nil {
			return nil, fmt.Errorf("github: derive CompleteURL: %w", err)
		}
		raw = parsed.Scheme + "://" + parsed.Host + "/c/auth/github/complete"
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return nil, errors.New("github: CompleteURL must be an absolute URL")
	}
	return parsed, nil
}

func absoluteURL(raw, fallback string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = fallback
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return "", errors.New("must be an absolute URL")
	}
	return parsed.String(), nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
