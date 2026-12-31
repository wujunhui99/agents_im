// Package oidctest provides a minimal in-process OIDC provider for tests:
// discovery, JWKS, authorization redirect and a token endpoint that validates
// the authorization code, PKCE verifier and client credentials. It is imported
// only by tests but lives outside _test.go so both the google provider tests and
// the oauth server flow tests can share it.
package oidctest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"
)

// testKey is generated once per test binary: RSA key generation is the slowest
// part of these tests and every fake provider can safely share it.
var (
	testKey     *rsa.PrivateKey
	testKeyOnce sync.Once
)

// TokenClaims describes the ID token the fake token endpoint returns. Zero
// values are filled with sensible defaults.
type TokenClaims struct {
	Issuer        string
	Audience      string
	Subject       string
	Email         string
	EmailVerified *bool
	Name          string
	Picture       string
	Nonce         string
	ExpiresAt     time.Time
	IssuedAt      time.Time
	KeyID         string
	Algorithm     string
}

// Server is a fake Google OIDC provider.
type Server struct {
	*httptest.Server

	ClientID     string
	ClientSecret string
	RedirectURL  string
	// Code is the only accepted authorization code.
	Code string
	// CodeChallenge is the S256 challenge the token endpoint requires.
	CodeChallenge string
	// Claims are returned by the token endpoint (Nonce is usually set per test).
	Claims TokenClaims
	// TokenStatus, when non-zero and not 200, makes the token endpoint fail.
	TokenStatus int
	// EnforceSingleUse makes the token endpoint reject a replayed authorization
	// code (Google does this; default off so one fake can serve several logins).
	EnforceSingleUse bool
	// DiscoveryIssuer overrides the issuer advertised by discovery. Defaults to
	// the httptest URL; tests use it to exercise Google's issuer spelling.
	DiscoveryIssuer string

	key       *rsa.PrivateKey
	mu        sync.Mutex
	exchanges int
	codeUsed  bool
}

// New starts a fake provider and registers cleanup-free teardown on Close.
func New() (*Server, error) {
	testKeyOnce.Do(func() {
		generated, err := rsa.GenerateKey(rand.Reader, 2048)
		if err == nil {
			testKey = generated
		}
	})
	if testKey == nil {
		return nil, fmt.Errorf("oidctest: generate rsa key failed")
	}
	s := &Server{
		ClientID:     "test-google-client",
		ClientSecret: "test-google-secret",
		Code:         "test-auth-code",
		Claims: TokenClaims{
			Subject:       "google-subject-1",
			Email:         "alice@example.test",
			Name:          "Alice",
			Picture:       "https://example.test/alice.png",
			EmailVerified: boolPtr(true),
		},
		key: testKey,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", s.handleDiscovery)
	mux.HandleFunc("GET /jwks", s.handleJWKS)
	mux.HandleFunc("GET /authorize", s.handleAuthorize)
	mux.HandleFunc("POST /token", s.handleToken)
	s.Server = httptest.NewServer(mux)
	s.RedirectURL = "https://app.example.test/c/auth/google/complete"
	return s, nil
}

// Close shuts the httptest server down.
func (s *Server) Close() {
	if s != nil && s.Server != nil {
		s.Server.Close()
	}
}

// Exchanges reports how many times the token endpoint was called successfully
// or not (useful for replay assertions).
func (s *Server) Exchanges() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exchanges
}

func (s *Server) handleDiscovery(w http.ResponseWriter, _ *http.Request) {
	issuer := s.DiscoveryIssuer
	if issuer == "" {
		issuer = s.Server.URL
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"issuer":                 issuer,
		"authorization_endpoint": s.Server.URL + "/authorize",
		"token_endpoint":         s.Server.URL + "/token",
		"jwks_uri":               s.Server.URL + "/jwks",
	})
}

func (s *Server) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"keys": []map[string]string{{
			"kty": "RSA",
			"kid": "test-key",
			"alg": "RS256",
			"use": "sig",
			"n":   base64.RawURLEncoding.EncodeToString(s.key.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString([]byte{0x01, 0x00, 0x01}),
		}},
	})
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("client_id") != s.ClientID || query.Get("response_type") != "code" {
		http.Error(w, "invalid authorization request", http.StatusBadRequest)
		return
	}
	target, _ := url.Parse(s.RedirectURL)
	values := target.Query()
	values.Set("code", s.Code)
	values.Set("state", query.Get("state"))
	target.RawQuery = values.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.exchanges++
	s.mu.Unlock()

	if s.TokenStatus != 0 && s.TokenStatus != http.StatusOK {
		writeJSON(w, s.TokenStatus, map[string]string{"error": "invalid_grant"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" ||
		r.PostForm.Get("code") != s.Code ||
		r.PostForm.Get("client_id") != s.ClientID ||
		r.PostForm.Get("client_secret") != s.ClientSecret ||
		r.PostForm.Get("redirect_uri") != s.RedirectURL {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "invalid_grant", "error_description": "code/client/redirect mismatch",
		})
		return
	}
	if s.EnforceSingleUse {
		s.mu.Lock()
		replayed := s.codeUsed
		s.codeUsed = true
		s.mu.Unlock()
		if replayed {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	}
	verifier := r.PostForm.Get("code_verifier")
	if verifier == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	sum := sha256.Sum256([]byte(verifier))
	if s.CodeChallenge != "" && base64.RawURLEncoding.EncodeToString(sum[:]) != s.CodeChallenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "invalid_grant", "error_description": "pkce mismatch",
		})
		return
	}
	raw, err := s.IssueIDToken(s.Claims)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": "fake-access-token",
		"token_type":   "Bearer",
		"expires_in":   3600,
		"id_token":     raw,
	})
}

// IssueIDToken signs c with the fake RSA key. Defaults are applied here so tests
// only set the fields they are exercising.
func (s *Server) IssueIDToken(c TokenClaims) (string, error) {
	if c.Issuer == "" {
		c.Issuer = s.Server.URL
	}
	if c.Audience == "" {
		c.Audience = s.ClientID
	}
	if c.Subject == "" {
		c.Subject = "google-subject-1"
	}
	if c.Email == "" {
		c.Email = "alice@example.test"
	}
	if c.EmailVerified == nil {
		c.EmailVerified = boolPtr(true)
	}
	if c.Name == "" {
		c.Name = "Alice"
	}
	if c.ExpiresAt.IsZero() {
		c.ExpiresAt = time.Now().Add(5 * time.Minute)
	}
	if c.IssuedAt.IsZero() {
		c.IssuedAt = time.Now()
	}
	if c.KeyID == "" {
		c.KeyID = "test-key"
	}
	if c.Algorithm == "" {
		c.Algorithm = "RS256"
	}

	header, err := json.Marshal(map[string]string{"alg": c.Algorithm, "kid": c.KeyID, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(map[string]any{
		"iss":            c.Issuer,
		"aud":            c.Audience,
		"sub":            c.Subject,
		"email":          c.Email,
		"email_verified": *c.EmailVerified,
		"name":           c.Name,
		"picture":        c.Picture,
		"nonce":          c.Nonce,
		"iat":            c.IssuedAt.Unix(),
		"exp":            c.ExpiresAt.Unix(),
	})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func boolPtr(v bool) *bool { return &v }

// CodeChallengeFor returns the S256 challenge for a PKCE verifier.
func CodeChallengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(verifier)))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
