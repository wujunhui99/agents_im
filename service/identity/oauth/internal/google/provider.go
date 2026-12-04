// Package google implements the relying-party side of Google's OpenID Connect
// Authorization Code + PKCE flow for human accounts.
//
// It intentionally uses only discovery + JWKS + the token endpoint: the browser
// is redirected to the discovery-provided authorization_endpoint, and the ID
// token is verified locally against the discovered JWKS. No Google SDK is needed
// and tests can point Issuer at an httptest server.
package google

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultIssuer is Google's OIDC issuer and discovery base.
	DefaultIssuer = "https://accounts.google.com"
	// Scope is the minimum scope: an ID token plus the profile fields we persist.
	Scope = "openid email profile"

	discoveryTTL = time.Hour
	jwksTTL      = time.Hour
	// maxClockSkew tolerates small clock differences when checking exp/iat.
	maxClockSkew = time.Minute
	maxBodyBytes = 1 << 20
)

// Errors are sentinels so the HTTP layer can map provider failures to stable
// user-facing error codes without leaking Google error text.
var (
	ErrUnavailable     = errors.New("google oidc provider unavailable")
	ErrInvalidIDToken  = errors.New("google id token is invalid")
	ErrEmailUnverified = errors.New("google email is not verified")
)

// Claims are the verified ID-token fields the login flow needs.
type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// Config is the provider configuration. Issuer doubles as the discovery base.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// DiscoveryURL overrides the OIDC discovery location. Empty derives
	// <Issuer>/.well-known/openid-configuration; tests point it at httptest.
	DiscoveryURL string
	HTTPClient   *http.Client
	Now          func() time.Time
}

// Provider is a concurrency-safe Google OIDC relying party. Discovery and JWKS
// documents are cached; an unknown key id triggers one bounded refresh so Google
// key rotation does not require a restart.
type Provider struct {
	issuer       string
	clientID     string
	clientSecret string
	redirectURL  string
	discoveryURL string
	httpClient   *http.Client
	now          func() time.Time

	mu             sync.Mutex
	discovery      *discovery
	discoveredAt   time.Time
	jwksURIFromDoc string
	jwks           map[string]*rsa.PublicKey
	jwksAt         time.Time
}

type discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// NewProvider validates cfg and returns a provider. Google login configuration
// is optional at the service level; callers decide when to construct it.
func NewProvider(cfg Config) (*Provider, error) {
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if issuer == "" {
		return nil, errors.New("google: Issuer is required")
	}
	clientID := strings.TrimSpace(cfg.ClientID)
	clientSecret := strings.TrimSpace(cfg.ClientSecret)
	redirectURL := strings.TrimSpace(cfg.RedirectURL)
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("google: ClientID and ClientSecret are required")
	}
	if redirectURL == "" {
		return nil, errors.New("google: RedirectURL is required")
	}
	if _, err := url.ParseRequestURI(redirectURL); err != nil {
		return nil, fmt.Errorf("google: RedirectURL is invalid: %w", err)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	discoveryURL := strings.TrimSpace(cfg.DiscoveryURL)
	if discoveryURL == "" {
		discoveryURL = issuer + "/.well-known/openid-configuration"
	}
	if _, err := url.ParseRequestURI(discoveryURL); err != nil {
		return nil, fmt.Errorf("google: DiscoveryURL is invalid: %w", err)
	}
	return &Provider{
		issuer:       issuer,
		clientID:     clientID,
		clientSecret: clientSecret,
		redirectURL:  redirectURL,
		discoveryURL: discoveryURL,
		httpClient:   client,
		now:          now,
	}, nil
}

// AuthorizationURL builds the Google consent redirect for one login attempt.
func (p *Provider) AuthorizationURL(ctx context.Context, state, nonce, codeChallenge string) (string, error) {
	doc, err := p.loadDiscovery(ctx)
	if err != nil {
		return "", err
	}
	endpoint, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil || !endpoint.IsAbs() {
		return "", fmt.Errorf("%w: authorization_endpoint is not absolute", ErrUnavailable)
	}
	query := endpoint.Query()
	query.Set("client_id", p.clientID)
	query.Set("redirect_uri", p.redirectURL)
	query.Set("response_type", "code")
	query.Set("scope", Scope)
	query.Set("state", state)
	query.Set("nonce", nonce)
	query.Set("code_challenge", codeChallenge)
	query.Set("code_challenge_method", "S256")
	// access_type=online: no refresh token is needed for a login-only flow.
	query.Set("access_type", "online")
	// Let the user choose which Google account to use, including a second one.
	query.Set("prompt", "select_account")
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// Exchange trades the one-time authorization code for tokens and verifies the
// returned ID token against discovery, JWKS, audience, issuer, expiry and nonce.
func (p *Provider) Exchange(ctx context.Context, code, codeVerifier, expectedNonce string) (*Claims, error) {
	doc, err := p.loadDiscovery(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(code) == "" || strings.TrimSpace(codeVerifier) == "" {
		return nil, fmt.Errorf("%w: authorization code and PKCE verifier are required", ErrInvalidIDToken)
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"redirect_uri":  {p.redirectURL},
		"code_verifier": {codeVerifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("%w: build token request: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: token endpoint: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read token response: %v", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		// Google error bodies contain only error codes; never log or return a
		// success body here, and bound what we include.
		detail := strings.TrimSpace(string(body))
		if len(detail) > 200 {
			detail = detail[:200]
		}
		return nil, fmt.Errorf("%w: token endpoint status %d: %s", ErrUnavailable, resp.StatusCode, detail)
	}
	var tokenResponse struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &tokenResponse); err != nil {
		return nil, fmt.Errorf("%w: decode token response: %v", ErrUnavailable, err)
	}
	if strings.TrimSpace(tokenResponse.IDToken) == "" {
		return nil, fmt.Errorf("%w: token endpoint returned no id_token", ErrUnavailable)
	}
	return p.VerifyIDToken(ctx, tokenResponse.IDToken, expectedNonce)
}

// VerifyIDToken verifies the RS256 signature and the standard claims. It returns
// ErrEmailUnverified when Google explicitly reports an unverified email, so the
// login flow can refuse to auto-link/create an account.
func (p *Provider) VerifyIDToken(ctx context.Context, rawToken, expectedNonce string) (*Claims, error) {
	headerSegment, payloadSegment, signatureSegment, err := splitJWT(rawToken)
	if err != nil {
		return nil, err
	}
	var header struct {
		Algorithm string `json:"alg"`
		KeyID     string `json:"kid"`
		Type      string `json:"typ"`
	}
	if err := decodeSegment(headerSegment, &header); err != nil {
		return nil, fmt.Errorf("%w: header: %v", ErrInvalidIDToken, err)
	}
	if header.Algorithm != "RS256" {
		return nil, fmt.Errorf("%w: alg %q is not RS256", ErrInvalidIDToken, header.Algorithm)
	}
	if header.Type != "" && !strings.EqualFold(header.Type, "JWT") {
		return nil, fmt.Errorf("%w: typ %q is not JWT", ErrInvalidIDToken, header.Type)
	}
	if header.KeyID == "" {
		return nil, fmt.Errorf("%w: missing kid", ErrInvalidIDToken)
	}

	key, err := p.key(ctx, header.KeyID)
	if err != nil {
		return nil, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(signatureSegment)
	if err != nil {
		return nil, fmt.Errorf("%w: signature encoding: %v", ErrInvalidIDToken, err)
	}
	digest := sha256.Sum256([]byte(headerSegment + "." + payloadSegment))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		return nil, fmt.Errorf("%w: signature verification failed", ErrInvalidIDToken)
	}

	var payload idTokenPayload
	if err := decodeSegment(payloadSegment, &payload); err != nil {
		return nil, fmt.Errorf("%w: payload: %v", ErrInvalidIDToken, err)
	}
	now := p.now().UTC()
	if !p.issuerMatches(payload.Issuer) {
		return nil, fmt.Errorf("%w: issuer %q", ErrInvalidIDToken, payload.Issuer)
	}
	audiences, err := payload.audiences()
	if err != nil {
		return nil, fmt.Errorf("%w: audience: %v", ErrInvalidIDToken, err)
	}
	if !containsString(audiences, p.clientID) {
		return nil, fmt.Errorf("%w: audience does not include client_id", ErrInvalidIDToken)
	}
	if payload.ExpiresAt <= 0 || !now.Before(time.Unix(payload.ExpiresAt, 0).Add(maxClockSkew)) {
		return nil, fmt.Errorf("%w: token is expired", ErrInvalidIDToken)
	}
	if payload.IssuedAt > 0 && time.Unix(payload.IssuedAt, 0).After(now.Add(maxClockSkew)) {
		return nil, fmt.Errorf("%w: token issued in the future", ErrInvalidIDToken)
	}
	// The nonce binds the ID token to the browser flow that started it. Return a
	// distinct error (still invalid-token) rather than reflecting the value.
	if subtle.ConstantTimeCompare([]byte(payload.Nonce), []byte(expectedNonce)) != 1 || expectedNonce == "" {
		return nil, fmt.Errorf("%w: nonce mismatch", ErrInvalidIDToken)
	}
	if strings.TrimSpace(payload.Subject) == "" {
		return nil, fmt.Errorf("%w: subject is empty", ErrInvalidIDToken)
	}

	email := strings.ToLower(strings.TrimSpace(payload.Email))
	if email == "" || !strings.Contains(email, "@") {
		return nil, fmt.Errorf("%w: email is empty or malformed", ErrInvalidIDToken)
	}
	verified, err := payload.emailVerified()
	if err != nil {
		return nil, fmt.Errorf("%w: email_verified: %v", ErrInvalidIDToken, err)
	}
	if !verified {
		return nil, ErrEmailUnverified
	}
	return &Claims{
		Subject:       strings.TrimSpace(payload.Subject),
		Email:         email,
		EmailVerified: verified,
		Name:          strings.TrimSpace(payload.Name),
		Picture:       strings.TrimSpace(payload.Picture),
	}, nil
}

// issuerMatches accepts Google's two documented ID-token issuer spellings.
// Google returns either "https://accounts.google.com" or the legacy
// "accounts.google.com"; discovery always advertises the https form.
func (p *Provider) issuerMatches(issuer string) bool {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == p.issuer {
		return true
	}
	return p.issuer == "https://accounts.google.com" && issuer == "accounts.google.com"
}

func (p *Provider) loadDiscovery(ctx context.Context) (*discovery, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discovery != nil && p.now().Sub(p.discoveredAt) < discoveryTTL {
		return p.discovery, nil
	}
	endpoint := p.discoveryURL
	var doc discovery
	if err := p.getJSON(ctx, endpoint, &doc); err != nil {
		return nil, err
	}
	if strings.TrimRight(doc.Issuer, "/") != p.issuer {
		return nil, fmt.Errorf("%w: discovery issuer %q does not match configured issuer", ErrUnavailable, doc.Issuer)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return nil, fmt.Errorf("%w: discovery document is incomplete", ErrUnavailable)
	}
	p.discovery = &doc
	p.discoveredAt = p.now()
	// Bind the JWKS to the issuer that also supplied the discovery document.
	p.jwksURIFromDoc = doc.JWKSURI
	return p.discovery, nil
}

func (p *Provider) key(ctx context.Context, keyID string) (*rsa.PublicKey, error) {
	if key, _ := p.cachedKey(keyID); key != nil {
		return key, nil
	}
	// VerifyIDToken may be called directly (e.g. a callback retry) without a
	// preceding Exchange; make sure discovery has supplied the JWKS URI.
	if _, err := p.loadDiscovery(ctx); err != nil {
		return nil, err
	}
	keys, err := p.refreshJWKS(ctx)
	if err != nil {
		return nil, err
	}
	key, ok := keys[keyID]
	if !ok || key == nil {
		return nil, fmt.Errorf("%w: unknown signing key %q", ErrInvalidIDToken, keyID)
	}
	return key, nil
}

func (p *Provider) cachedKey(keyID string) (*rsa.PublicKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.jwks == nil || p.now().Sub(p.jwksAt) >= jwksTTL {
		return nil, nil
	}
	return p.jwks[keyID], nil
}

func (p *Provider) refreshJWKS(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Another request may have refreshed while this one waited for the lock.
	if p.jwks != nil && p.now().Sub(p.jwksAt) < time.Minute {
		return p.jwks, nil
	}
	if p.jwksURIFromDoc == "" {
		return nil, fmt.Errorf("%w: discovery has not been loaded", ErrUnavailable)
	}
	var set jwksDocument
	if err := p.getJSON(ctx, p.jwksURIFromDoc, &set); err != nil {
		return nil, err
	}
	keys := make(map[string]*rsa.PublicKey, len(set.Keys))
	for _, jwk := range set.Keys {
		if !strings.EqualFold(jwk.KeyType, "RSA") {
			continue
		}
		if jwk.Algorithm != "" && !strings.EqualFold(jwk.Algorithm, "RS256") {
			continue
		}
		publicKey, err := jwk.rsaPublicKey()
		if err != nil {
			continue
		}
		keyID := jwk.KeyID
		if keyID == "" {
			keyID = jwk.thumbprint()
		}
		keys[keyID] = publicKey
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: JWKS has no usable RS256 keys", ErrUnavailable)
	}
	p.jwks = keys
	p.jwksAt = p.now()
	return keys, nil
}

func (p *Provider) getJSON(ctx context.Context, endpoint string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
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
		return fmt.Errorf("%w: %s returned status %d", ErrUnavailable, endpoint, resp.StatusCode)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrUnavailable, endpoint, err)
	}
	return nil
}

type idTokenPayload struct {
	Issuer        string          `json:"iss"`
	Audience      json.RawMessage `json:"aud"`
	Subject       string          `json:"sub"`
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
	Name          string          `json:"name"`
	Picture       string          `json:"picture"`
	Nonce         string          `json:"nonce"`
	ExpiresAt     int64           `json:"exp"`
	IssuedAt      int64           `json:"iat"`
}

func (p idTokenPayload) audiences() ([]string, error) {
	if len(p.Audience) == 0 || string(p.Audience) == "null" {
		return nil, errors.New("missing")
	}
	var single string
	if err := json.Unmarshal(p.Audience, &single); err == nil {
		return []string{single}, nil
	}
	var multiple []string
	if err := json.Unmarshal(p.Audience, &multiple); err != nil {
		return nil, err
	}
	return multiple, nil
}

func (p idTokenPayload) emailVerified() (bool, error) {
	if len(p.EmailVerified) == 0 || string(p.EmailVerified) == "null" {
		return false, errors.New("missing")
	}
	var value bool
	if err := json.Unmarshal(p.EmailVerified, &value); err == nil {
		return value, nil
	}
	var text string
	if err := json.Unmarshal(p.EmailVerified, &text); err != nil {
		return false, err
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(text))
	if err != nil {
		return false, err
	}
	return parsed, nil
}

type jwksDocument struct {
	Keys []jwk `json:"keys"`
}

type jwk struct {
	KeyType   string `json:"kty"`
	KeyID     string `json:"kid"`
	Algorithm string `json:"alg"`
	Use       string `json:"use"`
	Modulus   string `json:"n"`
	Exponent  string `json:"e"`
}

func (k jwk) rsaPublicKey() (*rsa.PublicKey, error) {
	modulus, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(k.Modulus))
	if err != nil {
		return nil, err
	}
	exponent, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(k.Exponent))
	if err != nil {
		return nil, err
	}
	if len(modulus) == 0 || len(exponent) == 0 || len(exponent) > 4 {
		return nil, errors.New("invalid RSA key material")
	}
	e := 0
	for _, b := range exponent {
		e = e<<8 | int(b)
	}
	if e < 3 {
		return nil, errors.New("invalid RSA exponent")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: e}, nil
}

// thumbprint is a deterministic fallback id for a key without kid (RFC 7638-ish
// minimal form is not needed here: Google always sets kid).
func (k jwk) thumbprint() string {
	sum := sha256.Sum256([]byte(k.KeyType + "|" + k.Modulus + "|" + k.Exponent))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func splitJWT(raw string) (header, payload, signature string, err error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("%w: expected three segments", ErrInvalidIDToken)
	}
	return parts[0], parts[1], parts[2], nil
}

func decodeSegment(segment string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
