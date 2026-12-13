package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/middleware"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/useragent"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

// socialIdentity is the provider-neutral projection of a verified external
// identity. Google and GitHub both resolve through the same account-linking
// rules so the two login paths cannot drift apart.
type socialIdentity struct {
	Provider string
	Subject  string
	Email    string
	Name     string
	Picture  string
}

var (
	errSocialAccountLinked = errors.New("social identity is already linked to another account")
	errSocialAccountKind   = errors.New("social identity resolves to a non-human account")
)

// resolveSocialAccount applies the account-linking rules in order:
//  1. known (provider, subject) -> log into that account;
//  2. same human email -> link (auto-verify if the local email was unverified);
//  3. only an Agent exists with that email -> create a human account;
//  4. otherwise create a human account with a verified email.
//
// Agent accounts are never returned by the typed human lookup and are never
// bound: an email that only has an Agent account falls through to step 3.
func (s *Server) resolveSocialAccount(ctx context.Context, identity socialIdentity) (string, error) {
	identity.Email = strings.ToLower(strings.TrimSpace(identity.Email))
	identity.Subject = strings.TrimSpace(identity.Subject)
	if identity.Provider == "" || identity.Subject == "" || identity.Email == "" {
		return "", errSocialAccountKind
	}
	bound, err := s.store.FindIdentity(ctx, identity.Provider, identity.Subject)
	if err == nil {
		user, userErr := s.loadHumanUser(ctx, bound.AccountID)
		if userErr != nil {
			return "", userErr
		}
		if err := s.store.TouchIdentity(ctx, identity.Provider, identity.Subject, identity.Email, true, identity.Picture, s.now().UTC()); err != nil {
			return "", err
		}
		s.maybeSetSocialAvatar(ctx, user.GetUserId(), identity.Picture)
		return user.GetUserId(), nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}

	existing, err := s.accounts.GetAccountByEmail(ctx, &userclient.GetAccountByEmailRequest{
		Email:       identity.Email,
		AccountType: string(sharemodel.AccountKindHuman),
	})
	if err == nil {
		user := existing.GetUser()
		if sharemodel.AccountKindForType(sharemodel.AccountType(user.GetAccountType())) != sharemodel.AccountKindHuman {
			return "", errSocialAccountKind
		}
		// The typed human lookup already excludes Agents; keep an explicit guard
		// so a future query change cannot silently bind an Agent.
		if err := s.autoVerifyLocalEmail(ctx, user.GetUserId(), identity.Provider, identity.Email); err != nil {
			return "", err
		}
		if err := s.bindSocialIdentity(ctx, user.GetUserId(), identity); err != nil {
			return "", err
		}
		s.maybeSetSocialAvatar(ctx, user.GetUserId(), identity.Picture)
		return user.GetUserId(), nil
	}
	if status.Code(err) != codes.NotFound {
		return "", err
	}

	created, err := s.users.CreateUser(ctx, &userclient.CreateUserRequest{
		Email:           identity.Email,
		DisplayName:     displayNameFor(identity.Name, identity.Email),
		Name:            displayNameFor(identity.Name, identity.Email),
		AccountType:     string(sharemodel.AccountTypeUser),
		EmailVerifiedAt: s.now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		if status.Code(err) != codes.AlreadyExists {
			return "", err
		}
		// A concurrent request created the human account first; link this one.
		raced, lookupErr := s.accounts.GetAccountByEmail(ctx, &userclient.GetAccountByEmailRequest{
			Email:       identity.Email,
			AccountType: string(sharemodel.AccountKindHuman),
		})
		if lookupErr != nil {
			return "", lookupErr
		}
		if err := s.bindSocialIdentity(ctx, raced.GetUser().GetUserId(), identity); err != nil {
			return "", err
		}
		s.maybeSetSocialAvatar(ctx, raced.GetUser().GetUserId(), identity.Picture)
		return raced.GetUser().GetUserId(), nil
	}
	user := created.GetUser()
	if err := s.bindSocialIdentity(ctx, user.GetUserId(), identity); err != nil {
		return "", err
	}
	s.maybeSetSocialAvatar(ctx, user.GetUserId(), identity.Picture)
	s.logger.Printf("%s oauth: created human account %s from email %s", identity.Provider, user.GetUserId(), identity.Email)
	return user.GetUserId(), nil
}

func (s *Server) bindSocialIdentity(ctx context.Context, accountID string, identity socialIdentity) error {
	now := s.now().UTC()
	err := s.store.BindIdentity(ctx, store.Identity{
		Provider:      identity.Provider,
		Subject:       identity.Subject,
		AccountID:     accountID,
		Email:         identity.Email,
		EmailVerified: true,
		Picture:       identity.Picture,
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
	// account already has a different subject for this provider. Only the
	// former is safe.
	existing, findErr := s.store.FindIdentity(ctx, identity.Provider, identity.Subject)
	if findErr == nil {
		if existing.AccountID == accountID {
			return nil
		}
		return errSocialAccountLinked
	}
	if !errors.Is(findErr, store.ErrNotFound) {
		return findErr
	}
	return errSocialAccountLinked
}

// autoVerifyLocalEmail lets a provider-verified email satisfy the local
// verification requirement. SetAccountEmailVerified is idempotent and only
// updates currently-unverified rows, so an already-verified account is a no-op.
func (s *Server) autoVerifyLocalEmail(ctx context.Context, accountID, provider, email string) error {
	local, err := s.store.FindAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if local.EmailVerified {
		return nil
	}
	if strings.TrimSpace(local.Email) != strings.TrimSpace(email) {
		// The account email changed between lookup and verification; refuse to
		// mark a different address verified based on the provider's claim.
		return errSocialAccountKind
	}
	if _, err := s.accounts.SetAccountEmailVerified(ctx, &userclient.SetAccountEmailVerifiedRequest{
		Email:       email,
		AccountType: string(sharemodel.AccountKindHuman),
	}); err != nil {
		return err
	}
	s.logger.Printf("%s oauth: auto-verified local email for account %s", provider, accountID)
	return nil
}

func (s *Server) loadHumanUser(ctx context.Context, accountID string) (*userclient.UserEntity, error) {
	resp, err := s.users.GetUserByID(ctx, &userclient.GetUserByIDRequest{UserId: accountID})
	if err != nil {
		return nil, err
	}
	user := resp.GetUser()
	if sharemodel.AccountKindForType(sharemodel.AccountType(user.GetAccountType())) != sharemodel.AccountKindHuman {
		return nil, errSocialAccountKind
	}
	return user, nil
}

// maybeSetSocialAvatar uses the provider profile picture as the human avatar on
// first login, without overwriting an avatar the user already chose.
func (s *Server) maybeSetSocialAvatar(ctx context.Context, accountID, picture string) {
	if strings.TrimSpace(picture) == "" || accountID == "" {
		return
	}
	if err := s.store.SetAvatarURLIfEmpty(ctx, accountID, picture); err != nil {
		s.logger.Printf("oauth: set avatar for %s: %v", accountID, err)
	}
}

// issueSocialLogin signs a normal human JWT (with auth_provider set), records an
// independent login session, and serializes the /auth/login-compatible payload.
// The device label/IP/User-Agent are display metadata for the account-security
// device list; they never carry the token.
func (s *Server) issueSocialLogin(ctx context.Context, accountID, authProvider, loginIP, userAgent string) ([]byte, error) {
	user, err := s.loadHumanUser(ctx, accountID)
	if err != nil {
		return nil, err
	}
	accountType, ok := sharemodel.NormalizeAccountType(user.GetAccountType())
	if !ok {
		accountType = sharemodel.AccountTypeUser
	}
	// Each login picks its own platform token instead of the hardcoded "web",
	// so sessions from different OS families stay distinguishable.
	device := useragent.Platform(userAgent)
	rawToken, tokenClaims, err := s.loginTokens.IssueForAccountWithProvider(
		user.GetUserId(), user.GetPublicUserId(), user.GetEmail(),
		string(sharemodel.AccountKindForType(accountType)), authProvider, device, loginIP)
	if err != nil {
		return nil, err
	}
	ttl := tokenClaims.ExpiresAt.Sub(tokenClaims.IssuedAt)
	session := middleware.Session{
		UserID:       tokenClaims.UserID,
		JTI:          tokenClaims.JTI,
		Device:       tokenClaims.Device,
		DeviceName:   useragent.Describe(userAgent),
		UserAgent:    useragent.RawUserAgent(userAgent),
		IP:           loginIP,
		AuthProvider: authProvider,
		CreatedAt:    tokenClaims.IssuedAt,
		LastSeenAt:   tokenClaims.IssuedAt,
		ExpiresAt:    tokenClaims.ExpiresAt,
	}
	if err := s.sessions.Create(ctx, session, ttl, s.cfg.SessionMaxPerUser); err != nil {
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

func displayNameFor(name, email string) string {
	name = strings.TrimSpace(name)
	if name != "" {
		return name
	}
	if at := strings.Index(email, "@"); at > 0 {
		return email[:at]
	}
	return email
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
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
