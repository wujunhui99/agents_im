package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

// googleProvider is the only supported provider for human social login.
const googleProvider = "google"

// googleStateCookie binds the browser that started the flow to the callback.
// The Redis state is still the source of truth and is consumed exactly once.
const googleStateCookie = "agtim_google_state"

var (
	errGoogleAccountLinked = errors.New("google identity is already linked to another account")
	errGoogleAccountKind   = errors.New("google identity resolves to a non-human account")
)

// authData mirrors the /auth/login JSON payload field-for-field so the SPA can
// persist a Google session with the same code path as password login.
type authData struct {
	UserID        string `json:"user_id"`
	Identifier    string `json:"identifier,optional"`
	Email         string `json:"email,optional"`
	DisplayName   string `json:"display_name,optional"`
	Name          string `json:"name,optional"`
	Gender        string `json:"gender,optional"`
	BirthDate     string `json:"birth_date,optional"`
	Region        string `json:"region,optional"`
	AccountType   string `json:"account_type,optional"`
	AvatarMediaID string `json:"avatar_media_id,optional"`
	AvatarURL     string `json:"avatar_url,optional"`
	Token         string `json:"token"`
	ExpiresAt     string `json:"expires_at"`
}

func (s *Server) googleReady(w http.ResponseWriter) bool {
	if s.google != nil && s.googleStates != nil && s.loginTokens != nil && s.sessions != nil && s.users != nil && s.accounts != nil {
		return true
	}
	response.WriteJSON(w, http.StatusServiceUnavailable,
		string(apperror.CodeServiceUnavailable), "google login is not configured", nil)
	return false
}

// handleGoogleStart creates a one-time Redis state (state + nonce + PKCE
// verifier) and redirects the browser to Google's consent screen.
func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	state, err := google.NewState()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	nonce, err := google.NewNonce()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	verifier, challenge, err := google.NewPKCE()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	if err := s.googleStates.PutState(r.Context(), state, google.LoginState{
		Nonce:        nonce,
		CodeVerifier: verifier,
	}, google.StateTTL); err != nil {
		s.logger.Printf("google oauth: store state: %v", err)
		s.writeGoogleError(w, apperror.ServiceUnavailable("google login is temporarily unavailable"))
		return
	}
	target, err := s.google.AuthorizationURL(r.Context(), state, nonce, challenge)
	if err != nil {
		s.logger.Printf("google oauth: build authorization url: %v", err)
		s.writeGoogleError(w, apperror.ServiceUnavailable("google login is temporarily unavailable"))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Value:    state,
		Path:     "/auth/google",
		MaxAge:   int(google.StateTTL.Seconds()),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, target, http.StatusFound)
}

// handleGoogleCallback consumes the state, exchanges the code, verifies the ID
// token, resolves/creates the human account, then hands a 60-second one-time
// code to the SPA. The JWT never appears in a URL.
func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	query := r.URL.Query()
	if query.Get("error") != "" {
		s.clearGoogleStateCookie(w, r)
		s.redirectGoogleError(w, r, "access_denied")
		return
	}
	code := strings.TrimSpace(query.Get("code"))
	state := strings.TrimSpace(query.Get("state"))
	if code == "" || state == "" || len(code) > 512 || len(state) > 512 {
		s.redirectGoogleError(w, r, "invalid_request")
		return
	}
	cookie, err := r.Cookie(googleStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		s.redirectGoogleError(w, r, "invalid_state")
		return
	}
	loginState, ok, err := s.googleStates.ConsumeState(r.Context(), state)
	if err != nil {
		s.logger.Printf("google oauth: consume state: %v", err)
		s.redirectGoogleError(w, r, "server_error")
		return
	}
	if !ok {
		s.redirectGoogleError(w, r, "invalid_state")
		return
	}
	s.clearGoogleStateCookie(w, r)

	claims, err := s.google.Exchange(r.Context(), code, loginState.CodeVerifier, loginState.Nonce)
	if err != nil {
		switch {
		case errors.Is(err, google.ErrEmailUnverified):
			s.logger.Printf("google oauth: rejected unverified google email")
			s.redirectGoogleError(w, r, "email_unverified")
		case errors.Is(err, google.ErrInvalidIDToken):
			s.logger.Printf("google oauth: invalid id token: %v", err)
			s.redirectGoogleError(w, r, "invalid_token")
		default:
			s.logger.Printf("google oauth: token exchange: %v", err)
			s.redirectGoogleError(w, r, "google_unavailable")
		}
		return
	}

	accountID, err := s.resolveGoogleAccount(r.Context(), claims)
	if err != nil {
		if errors.Is(err, errGoogleAccountLinked) || errors.Is(err, errGoogleAccountKind) {
			s.logger.Printf("google oauth: account conflict for google subject %q: %v", claims.Subject, err)
			s.redirectGoogleError(w, r, "account_conflict")
			return
		}
		s.logger.Printf("google oauth: resolve account: %v", err)
		s.redirectGoogleError(w, r, "login_failed")
		return
	}

	payload, err := s.issueGoogleLogin(r.Context(), accountID, claims, clientIP(r))
	if err != nil {
		s.logger.Printf("google oauth: issue login for %s: %v", accountID, err)
		s.redirectGoogleError(w, r, "login_failed")
		return
	}
	loginCode, err := google.NewLoginCode()
	if err != nil {
		s.redirectGoogleError(w, r, "server_error")
		return
	}
	if err := s.googleStates.PutLoginCode(r.Context(), loginCode, payload, google.LoginCodeTTL); err != nil {
		s.logger.Printf("google oauth: store login code: %v", err)
		s.redirectGoogleError(w, r, "server_error")
		return
	}
	target, err := s.googleCompleteURL()
	if err != nil {
		s.logger.Printf("google oauth: complete url: %v", err)
		s.writeGoogleError(w, apperror.Internal("google login redirect is not configured"))
		return
	}
	query = target.Query()
	query.Set("code", loginCode)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// handleGoogleExchange swaps the one-time login code for the same JWT/user
// payload /auth/login returns. The code is consumed atomically.
func (s *Server) handleGoogleExchange(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request struct {
		Code string `json:"code"`
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		s.writeGoogleError(w, apperror.InvalidArgument("code is required"))
		return
	}
	code := strings.TrimSpace(request.Code)
	if code == "" || len(code) > 512 {
		s.writeGoogleError(w, apperror.InvalidArgument("code is required"))
		return
	}
	payload, ok, err := s.googleStates.ConsumeLoginCode(r.Context(), code)
	if err != nil {
		s.logger.Printf("google oauth: consume login code: %v", err)
		s.writeGoogleError(w, apperror.Internal("login code could not be consumed"))
		return
	}
	if !ok {
		s.writeGoogleError(w, apperror.Unauthenticated("login code is invalid or expired"))
		return
	}
	response.WriteOK(w, json.RawMessage(payload))
}

// maybeSetGoogleAvatar uses the Google profile picture as the human avatar on
// first login, without overwriting an avatar the user already chose.
func (s *Server) maybeSetGoogleAvatar(ctx context.Context, accountID, picture string) {
	if strings.TrimSpace(picture) == "" || accountID == "" {
		return
	}
	if err := s.store.SetAvatarURLIfEmpty(ctx, accountID, picture); err != nil {
		s.logger.Printf("google oauth: set avatar for %s: %v", accountID, err)
	}
}

// resolveGoogleAccount applies the account-linking rules in order:
//  1. known (google, sub) -> log into that account;
//  2. same human email -> link (auto-verify if the local email was unverified);
//  3. otherwise create a human account with a verified email.
//
// Agent accounts are never returned by the typed human lookup and are never
// bound: an email that only has an Agent account falls through to step 3.
func (s *Server) resolveGoogleAccount(ctx context.Context, claims *google.Claims) (string, error) {
	identity, err := s.store.FindIdentity(ctx, googleProvider, claims.Subject)
	if err == nil {
		user, userErr := s.loadHumanUser(ctx, identity.AccountID)
		if userErr != nil {
			return "", userErr
		}
		if err := s.store.TouchIdentity(ctx, googleProvider, claims.Subject, claims.Email, true, claims.Picture, s.now().UTC()); err != nil {
			return "", err
		}
		s.maybeSetGoogleAvatar(ctx, user.GetUserId(), claims.Picture)
		return user.GetUserId(), nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}

	existing, err := s.accounts.GetAccountByEmail(ctx, &userclient.GetAccountByEmailRequest{
		Email:       claims.Email,
		AccountType: string(sharemodel.AccountKindHuman),
	})
	if err == nil {
		user := existing.GetUser()
		if sharemodel.AccountKindForType(sharemodel.AccountType(user.GetAccountType())) != sharemodel.AccountKindHuman {
			return "", errGoogleAccountKind
		}
		// The typed human lookup already excludes Agents; keep an explicit guard
		// so a future query change cannot silently bind an Agent.
		if err := s.autoVerifyLocalEmail(ctx, user.GetUserId(), claims); err != nil {
			return "", err
		}
		if err := s.bindGoogleIdentity(ctx, user.GetUserId(), claims); err != nil {
			return "", err
		}
		s.maybeSetGoogleAvatar(ctx, user.GetUserId(), claims.Picture)
		return user.GetUserId(), nil
	}
	if status.Code(err) != codes.NotFound {
		return "", err
	}

	created, err := s.users.CreateUser(ctx, &userclient.CreateUserRequest{
		Email:           claims.Email,
		DisplayName:     displayNameForClaims(claims),
		Name:            displayNameForClaims(claims),
		AccountType:     string(sharemodel.AccountTypeUser),
		EmailVerifiedAt: s.now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		if status.Code(err) != codes.AlreadyExists {
			return "", err
		}
		// A concurrent request created the human account first; link this one.
		raced, lookupErr := s.accounts.GetAccountByEmail(ctx, &userclient.GetAccountByEmailRequest{
			Email:       claims.Email,
			AccountType: string(sharemodel.AccountKindHuman),
		})
		if lookupErr != nil {
			return "", lookupErr
		}
		if err := s.bindGoogleIdentity(ctx, raced.GetUser().GetUserId(), claims); err != nil {
			return "", err
		}
		s.maybeSetGoogleAvatar(ctx, raced.GetUser().GetUserId(), claims.Picture)
		return raced.GetUser().GetUserId(), nil
	}
	user := created.GetUser()
	if err := s.bindGoogleIdentity(ctx, user.GetUserId(), claims); err != nil {
		return "", err
	}
	s.maybeSetGoogleAvatar(ctx, user.GetUserId(), claims.Picture)
	s.logger.Printf("google oauth: created human account %s from google email %s", user.GetUserId(), claims.Email)
	return user.GetUserId(), nil
}

func (s *Server) bindGoogleIdentity(ctx context.Context, accountID string, claims *google.Claims) error {
	now := s.now().UTC()
	err := s.store.BindIdentity(ctx, store.Identity{
		Provider:      googleProvider,
		Subject:       claims.Subject,
		AccountID:     accountID,
		Email:         claims.Email,
		EmailVerified: true,
		Picture:       claims.Picture,
		CreatedAt:     now,
		LastLoginAt:   &now,
	})
	if err == nil {
		return nil
	}
	if !errors.Is(err, store.ErrConflict) {
		return err
	}
	// Either this exact (provider, subject) was inserted concurrently, or the
	// account already has a different Google subject. Only the former is safe.
	existing, findErr := s.store.FindIdentity(ctx, googleProvider, claims.Subject)
	if findErr == nil {
		if existing.AccountID == accountID {
			return nil
		}
		return errGoogleAccountLinked
	}
	if !errors.Is(findErr, store.ErrNotFound) {
		return findErr
	}
	return errGoogleAccountLinked
}

// autoVerifyLocalEmail lets a Google-verified email satisfy the local
// verification requirement. SetAccountEmailVerified is idempotent and only
// updates currently-unverified rows, so an already-verified account is a no-op.
func (s *Server) autoVerifyLocalEmail(ctx context.Context, accountID string, claims *google.Claims) error {
	local, err := s.store.FindAccount(ctx, accountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return err
	}
	if local.EmailVerified {
		return nil
	}
	if strings.TrimSpace(local.Email) != strings.TrimSpace(claims.Email) {
		// The account email changed between lookup and verification; refuse to
		// mark a different address verified based on Google's claim.
		return errGoogleAccountKind
	}
	if _, err := s.accounts.SetAccountEmailVerified(ctx, &userclient.SetAccountEmailVerifiedRequest{
		Email:       claims.Email,
		AccountType: string(sharemodel.AccountKindHuman),
	}); err != nil {
		return err
	}
	s.logger.Printf("google oauth: auto-verified local email for account %s using google", accountID)
	return nil
}

func (s *Server) loadHumanUser(ctx context.Context, accountID string) (*userclient.UserEntity, error) {
	resp, err := s.users.GetUserByID(ctx, &userclient.GetUserByIDRequest{UserId: accountID})
	if err != nil {
		return nil, err
	}
	user := resp.GetUser()
	if sharemodel.AccountKindForType(sharemodel.AccountType(user.GetAccountType())) != sharemodel.AccountKindHuman {
		return nil, errGoogleAccountKind
	}
	return user, nil
}

// issueGoogleLogin signs a normal human JWT (auth_provider=google), records the
// active session, and serializes the /auth/login-compatible payload.
func (s *Server) issueGoogleLogin(ctx context.Context, accountID string, claims *google.Claims, loginIP string) ([]byte, error) {
	user, err := s.loadHumanUser(ctx, accountID)
	if err != nil {
		return nil, err
	}
	accountType, ok := sharemodel.NormalizeAccountType(user.GetAccountType())
	if !ok {
		accountType = sharemodel.AccountTypeUser
	}
	rawToken, tokenClaims, err := s.loginTokens.IssueForAccountWithProvider(
		user.GetUserId(), user.GetPublicUserId(), user.GetEmail(),
		string(sharemodel.AccountKindForType(accountType)), googleProvider, "web", loginIP)
	if err != nil {
		return nil, err
	}
	ttl := tokenClaims.ExpiresAt.Sub(tokenClaims.IssuedAt)
	if err := s.sessions.SetActive(ctx, tokenClaims.UserID, tokenClaims.Device, tokenClaims.JTI, ttl); err != nil {
		return nil, err
	}
	publicUserID := tokenClaims.PublicUserID
	if publicUserID == "" {
		publicUserID = user.GetPublicUserId()
	}
	if publicUserID == "" {
		publicUserID = tokenClaims.UserID
	}
	payload := authData{
		UserID:        publicUserID,
		Identifier:    user.GetEmail(),
		Email:         user.GetEmail(),
		DisplayName:   user.GetDisplayName(),
		Name:          user.GetName(),
		Gender:        user.GetGender(),
		BirthDate:     user.GetBirthDate(),
		Region:        user.GetRegion(),
		AccountType:   user.GetAccountType(),
		AvatarMediaID: publicOrInternal(user.GetPublicAvatarMediaId(), user.GetAvatarMediaId()),
		AvatarURL:     user.GetAvatarUrl(),
		Token:         rawToken,
		ExpiresAt:     tokenClaims.ExpiresAt.UTC().Format(time.RFC3339),
	}
	return json.Marshal(payload)
}

func (s *Server) writeGoogleError(w http.ResponseWriter, err error) {
	appErr := apperror.From(err)
	response.WriteJSON(w, apperror.HTTPStatus(appErr), string(appErr.Code), appErr.Message, nil)
}

func (s *Server) redirectGoogleError(w http.ResponseWriter, r *http.Request, code string) {
	target, err := s.googleCompleteURL()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login redirect is not configured"))
		return
	}
	query := target.Query()
	query.Set("error", code)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) googleCompleteURL() (*url.URL, error) {
	raw := strings.TrimSpace(s.cfg.Google.CompleteURL)
	if raw == "" {
		raw = strings.TrimSuffix(s.cfg.Google.RedirectURL, "/callback") + "/complete"
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() {
		return nil, errors.New("google complete url is invalid")
	}
	return parsed, nil
}

func (s *Server) clearGoogleStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Value:    "",
		Path:     "/auth/google",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func displayNameForClaims(claims *google.Claims) string {
	name := strings.TrimSpace(claims.Name)
	if name != "" {
		return name
	}
	if at := strings.Index(claims.Email, "@"); at > 0 {
		return claims.Email[:at]
	}
	return claims.Email
}

func clientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		if first, _, ok := strings.Cut(forwarded, ","); ok {
			return strings.TrimSpace(first)
		}
		return forwarded
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}
