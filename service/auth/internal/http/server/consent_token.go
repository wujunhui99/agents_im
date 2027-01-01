package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// consentTokenTTL bounds how long a rendered consent form may be submitted.
// The token is a CSRF defence, not a session: after it expires the human simply
// reloads the MCP client (or the authorize page) and gets a new one.
const consentTokenTTL = 10 * time.Minute

var errConsentToken = errors.New("oauth: invalid or expired consent token")

// consentTokenClaims is the signed binding of one consent form. It covers every
// hidden authorize parameter plus the human account that rendered the form, so a
// cross-site POST cannot swap client, redirect_uri, scope, PKCE challenge or
// state.
type consentTokenClaims struct {
	ClientID      string `json:"client_id"`
	RedirectURI   string `json:"redirect_uri"`
	Scope         string `json:"scope"`
	Resource      string `json:"resource,omitempty"`
	State         string `json:"state"`
	CodeChallenge string `json:"code_challenge"`
	AccountID     string `json:"account_id"`
	ExpiresAt     int64  `json:"exp"`
}

// consentTokenSigner is the stateless HMAC-SHA256 signer behind the hidden
// consent_token input. The key is derived from the shared JWT secret with a
// purpose prefix, so it can never be confused with a login/OAuth token.
type consentTokenSigner struct {
	key []byte
}

func newConsentTokenSigner(accessSecret string) *consentTokenSigner {
	sum := sha256.Sum256([]byte("agents-im/oauth-consent/v1:" + accessSecret))
	return &consentTokenSigner{key: sum[:]}
}

func (s *consentTokenSigner) sign(claims consentTokenClaims, now time.Time) (string, error) {
	claims.ExpiresAt = now.UTC().Add(consentTokenTTL).Unix()
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (s *consentTokenSigner) verify(raw string, now time.Time) (consentTokenClaims, error) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return consentTokenClaims{}, errConsentToken
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	actual, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || subtle.ConstantTimeCompare(actual, expected) != 1 {
		return consentTokenClaims{}, errConsentToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return consentTokenClaims{}, errConsentToken
	}
	var claims consentTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return consentTokenClaims{}, errConsentToken
	}
	if claims.ExpiresAt <= 0 || !now.UTC().Before(time.Unix(claims.ExpiresAt, 0).UTC()) {
		return consentTokenClaims{}, errConsentToken
	}
	return claims, nil
}

func (s *Server) newConsentToken(params authorizeParams, accountID string) string {
	token, err := s.consentSigner.sign(consentTokenClaims{
		ClientID:      params.ClientID,
		RedirectURI:   params.RedirectURI,
		Scope:         params.Scope,
		Resource:      params.Resource,
		State:         params.State,
		CodeChallenge: params.CodeChallenge,
		AccountID:     accountID,
	}, s.now())
	if err != nil {
		// Cryptographically impossible for fixed-shape strings; an empty token
		// makes the POST fail closed rather than rendering an unsigned form.
		s.logger.Printf("oauth: sign consent token: %v", err)
		return ""
	}
	return token
}

func (s *Server) verifyConsentToken(raw string, params authorizeParams, accountID string) error {
	claims, err := s.consentSigner.verify(raw, s.now())
	if err != nil {
		return err
	}
	if claims.ClientID != params.ClientID ||
		claims.RedirectURI != params.RedirectURI ||
		claims.Scope != params.Scope ||
		claims.Resource != params.Resource ||
		claims.State != params.State ||
		claims.CodeChallenge != params.CodeChallenge ||
		claims.AccountID != accountID {
		return errConsentToken
	}
	return nil
}
