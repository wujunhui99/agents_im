package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// tokenResponse is the RFC 6749 §5.1 success body.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

// handleToken implements POST /c/auth/oauth/token for the three P1 grants.
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, errInvalidRequest("malformed form body"))
		return
	}

	switch r.PostForm.Get("grant_type") {
	case "client_credentials":
		// Only pre-provisioned Agent clients may use client_credentials; their
		// secret remains in agent_credentials.
		credential, oauthErr := s.authenticateAgentClient(r.Context(), r)
		if oauthErr != nil {
			writeOAuthError(w, oauthErr)
			return
		}
		s.handleClientCredentials(w, r, credential)
	case "authorization_code":
		client, oauthErr := s.authenticateOAuthClient(r.Context(), r)
		if oauthErr != nil {
			writeOAuthError(w, oauthErr)
			return
		}
		s.handleAuthorizationCode(w, r, client)
	case "refresh_token":
		client, oauthErr := s.authenticateOAuthClient(r.Context(), r)
		if oauthErr != nil {
			writeOAuthError(w, oauthErr)
			return
		}
		s.handleRefreshToken(w, r, client)
	default:
		writeOAuthError(w, errUnsupportedGrant())
	}
}

func (s *Server) handleClientCredentials(w http.ResponseWriter, r *http.Request, credential *store.Credential) {
	account, oauthErr := s.agentAccount(r, credential.AccountID)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	scopes, oauthErr := scopesForClient(r.PostForm.Get("scope"), credential.Scopes)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	accessToken, accessRow, expiresIn, oauthErr := s.issueAccessToken(r.Context(), account, credential.ClientID, scopes, "")
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	if err := s.store.SaveToken(r.Context(), accessRow); err != nil {
		s.logger.Printf("oauth: persist client_credentials token: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	// RFC 6749 §4.4.3: client_credentials must not issue a refresh token.
	writeOAuthJSON(w, http.StatusOK, tokenResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		ExpiresIn:   expiresIn,
		Scope:       scopes,
	})
}

func (s *Server) handleAuthorizationCode(w http.ResponseWriter, r *http.Request, client *store.Client) {
	code := strings.TrimSpace(r.PostForm.Get("code"))
	redirectURI := strings.TrimSpace(r.PostForm.Get("redirect_uri"))
	verifier := r.PostForm.Get("code_verifier")
	if code == "" || redirectURI == "" || verifier == "" {
		writeOAuthError(w, errInvalidRequest("code, redirect_uri and code_verifier are required"))
		return
	}

	now := s.now().UTC()
	codeHash := hashOpaqueToken(code)
	stored, err := s.store.FindAuthorizationCode(r.Context(), codeHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeOAuthError(w, errInvalidGrant("authorization code is invalid"))
			return
		}
		s.logger.Printf("oauth: find authorization code: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	switch {
	case stored.UsedAt != nil:
		writeOAuthError(w, errInvalidGrant("authorization code was already used"))
		return
	case !now.Before(stored.ExpiresAt):
		writeOAuthError(w, errInvalidGrant("authorization code expired"))
		return
	case stored.ClientID != client.ClientID:
		writeOAuthError(w, errInvalidGrant("authorization code was issued to another client"))
		return
	case stored.RedirectURI != redirectURI:
		writeOAuthError(w, errInvalidGrant("redirect_uri does not match the authorization request"))
		return
	case !verifyPKCE(verifier, stored.CodeChallenge):
		writeOAuthError(w, errInvalidGrant("PKCE verification failed"))
		return
	}
	if !scope.IsSubset(stored.Scope, client.Scopes) {
		writeOAuthError(w, errInvalidScope("authorization code scope exceeds the client's granted scopes"))
		return
	}

	account, oauthErr := s.grantAccount(r, stored.AccountID, stored.Scope)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	accessToken, accessRow, expiresIn, oauthErr := s.issueAccessToken(r.Context(), account, client.ClientID, stored.Scope, stored.ActAccountID)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	refreshToken, refreshRow, oauthErr := s.newRefreshToken(account, client.ClientID, stored.Scope, stored.ActAccountID)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	if err := s.store.ConsumeCodeAndSaveTokens(r.Context(), codeHash, now, []store.Token{accessRow, refreshRow}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeOAuthError(w, errInvalidGrant("authorization code was already used"))
			return
		}
		s.logger.Printf("oauth: exchange authorization code: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	writeOAuthJSON(w, http.StatusOK, tokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    expiresIn,
		RefreshToken: refreshToken,
		Scope:        stored.Scope,
	})
}

func (s *Server) handleRefreshToken(w http.ResponseWriter, r *http.Request, client *store.Client) {
	refreshToken := strings.TrimSpace(r.PostForm.Get("refresh_token"))
	if refreshToken == "" {
		writeOAuthError(w, errInvalidRequest("refresh_token is required"))
		return
	}
	now := s.now().UTC()
	refreshHash := hashOpaqueToken(refreshToken)
	stored, err := s.store.FindToken(r.Context(), refreshHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeOAuthError(w, errInvalidGrant("refresh token is invalid"))
			return
		}
		s.logger.Printf("oauth: find refresh token: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	switch {
	case stored.TokenType != store.TokenTypeRefresh:
		writeOAuthError(w, errInvalidGrant("token is not a refresh token"))
		return
	case stored.RevokedAt != nil:
		writeOAuthError(w, errInvalidGrant("refresh token was revoked"))
		return
	case !now.Before(stored.ExpiresAt):
		writeOAuthError(w, errInvalidGrant("refresh token expired"))
		return
	case stored.ClientID != client.ClientID:
		writeOAuthError(w, errInvalidGrant("refresh token was issued to another client"))
		return
	}

	scopes, oauthErr := scopesForClient(r.PostForm.Get("scope"), stored.Scope)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	// A CIMD document can narrow its scope set between fetches; fail closed
	// instead of minting a token wider than the client currently declares.
	if !scope.IsSubset(scopes, client.Scopes) {
		writeOAuthError(w, errInvalidScope("refresh token scope exceeds the client's granted scopes"))
		return
	}
	account, oauthErr := s.grantAccount(r, stored.AccountID, stored.Scope)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	accessToken, accessRow, expiresIn, oauthErr := s.issueAccessToken(r.Context(), account, client.ClientID, scopes, stored.ActAccountID)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	newRefreshToken, refreshRow, oauthErr := s.newRefreshToken(account, client.ClientID, scopes, stored.ActAccountID)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	if err := s.store.RotateTokens(r.Context(), refreshHash, now, []store.Token{accessRow, refreshRow}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeOAuthError(w, errInvalidGrant("refresh token was already rotated"))
			return
		}
		s.logger.Printf("oauth: rotate refresh token: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	writeOAuthJSON(w, http.StatusOK, tokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    expiresIn,
		RefreshToken: newRefreshToken,
		Scope:        scopes,
	})
}

// agentAccount loads the agent account and enforces the P1 policy: agent
// accounts with an email must have it verified. Owner-provisioned Agents have
// a blank email (issue #737) and are authorized by the human owner's OAuth
// consent instead; standalone registered Agents keep their verified email.
func (s *Server) agentAccount(r *http.Request, accountID string) (*store.Account, *oauthError) {
	account, err := s.store.FindAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errUnauthorizedClient("client account no longer exists")
		}
		s.logger.Printf("oauth: find account: %v", err)
		return nil, errServerError()
	}
	if account.AccountTypeDB != 2 {
		return nil, errUnauthorizedClient("client is not an agent account")
	}
	if strings.TrimSpace(account.Email) != "" && !account.EmailVerified {
		owned, err := s.store.IsOwnedAgent(r.Context(), account.AccountID)
		if err != nil {
			s.logger.Printf("oauth: check agent ownership: %v", err)
			return nil, errServerError()
		}
		if !owned {
			return nil, errUnauthorizedClient("agent email is not verified")
		}
	}
	if strings.TrimSpace(account.PublicID) == "" {
		return nil, errUnauthorizedClient("agent has no public id")
	}
	suspended, err := s.store.IsAgentSuspended(r.Context(), account.AccountID)
	if err != nil {
		s.logger.Printf("oauth: check agent suspension: %v", err)
		return nil, errServerError()
	}
	if suspended {
		return nil, errAgentSuspended()
	}
	return account, nil
}

// grantAccount resolves the subject of an authorization_code/refresh_token
// grant. Agent accounts keep the existing agent checks. A human account is only
// allowed for mail-only scopes (issue #830): the human account itself is the
// subject of the issued token, so no Agent needs to exist.
func (s *Server) grantAccount(r *http.Request, accountID, scopes string) (*store.Account, *oauthError) {
	account, err := s.store.FindAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errUnauthorizedClient("client account no longer exists")
		}
		s.logger.Printf("oauth: find account: %v", err)
		return nil, errServerError()
	}
	if account.AccountTypeDB == 2 {
		return s.agentAccount(r, accountID)
	}
	if !scope.IsMailOnly(scopes) {
		return nil, errUnauthorizedClient("human account grants are limited to mail-only scopes")
	}
	if !strings.HasPrefix(account.PublicID, "hum_") || !publicid.IsPublicID(account.PublicID) {
		return nil, errUnauthorizedClient("human account has no public id")
	}
	return account, nil
}
