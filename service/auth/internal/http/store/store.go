// Package store is the persistence boundary of the OAuth 2.1 authorization
// server. Every token and authorization code is stored only as its SHA-256 hash;
// the plaintext values live only in the HTTP response that issues them.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound reports a missing (or already consumed) row. Callers map it to the
// matching OAuth error (invalid_client / invalid_grant).
var ErrNotFound = errors.New("oauth store: not found")

// ErrConflict reports a unique/foreign-key conflict while binding an identity.
// Callers treat it as a concurrent link and re-read the row.
var ErrConflict = errors.New("oauth store: conflict")

// ErrAgentQuotaExceeded reports that the human owner reached the free owned
// Agent quota while trying to provision a new Agent for a client.
var ErrAgentQuotaExceeded = errors.New("oauth store: agent ownership quota exceeded")

// ErrAgentNotOwned reports that an explicit Agent selection is missing, not an
// owned Agent of the human authorizing the client, or not an Agent account.
var ErrAgentNotOwned = errors.New("oauth store: agent is not owned by this human")

// ErrAgentSelectionRequired reports that a full-MCP authorization did not say
// whether to use an owned Agent or create a new one.
var ErrAgentSelectionRequired = errors.New("oauth store: agent selection is required")

// Token types stored in oauth_tokens.token_type.
const (
	TokenTypeAccess  = "access"
	TokenTypeRefresh = "refresh"
)

// Client origins stored in oauth_clients.source.
const (
	// ClientSourceAgent is a pre-provisioned Agent client; its secret lives in
	// agent_credentials and its account_id is bound at registration time.
	ClientSourceAgent = "agent"
	// ClientSourceDCR is a client created by RFC 7591 dynamic registration.
	ClientSourceDCR = "dcr"
	// ClientSourceCIMD is a client identified by a Client ID Metadata Document
	// URL; only its metadata is persisted, the document stays authoritative.
	ClientSourceCIMD = "cimd"
)

// token_endpoint_auth_method values accepted by the authorization server.
const (
	AuthMethodClientSecretBasic = "client_secret_basic"
	AuthMethodClientSecretPost  = "client_secret_post"
	AuthMethodNone              = "none"
)

// Client is the OAuth client metadata of one Agent or dynamic client.
//
// AccountID is empty for DCR/CIMD clients: they do not belong to an Agent at
// registration time. The Agent that authorizes them is recorded on the
// authorization code / token / consent rows instead.
type Client struct {
	ClientID                string
	AccountID               string
	ClientName              string
	RedirectURIs            []string
	GrantTypes              []string
	Scopes                  string
	TokenEndpointAuthMethod string
	ClientSecretHash        string
	ClientURI               string
	LogoURI                 string
	SoftwareID              string
	Source                  string
	Revoked                 bool
}

// IsPublic reports whether the client authenticates with PKCE only (no secret).
func (c Client) IsPublic() bool {
	return c.TokenEndpointAuthMethod == AuthMethodNone
}

// HasGrant reports whether grantType is enabled for the client.
func (c Client) HasGrant(grantType string) bool {
	for _, value := range c.GrantTypes {
		if value == grantType {
			return true
		}
	}
	return false
}

// HasRedirectURI reports whether redirectURI is in the exact-match whitelist.
func (c Client) HasRedirectURI(redirectURI string) bool {
	for _, value := range c.RedirectURIs {
		if value == redirectURI {
			return true
		}
	}
	return false
}

// Credential is an active agent_credentials row (bcrypt secret + granted scopes).
type Credential struct {
	ClientID   string
	AccountID  string
	SecretHash string
	Scopes     string
	Revoked    bool
}

// Account is the identity projection the authorization server needs.
type Account struct {
	AccountID     string
	PublicID      string
	Email         string
	DisplayName   string
	AccountTypeDB int64
	EmailVerified bool
}

// OwnedAgent is an Agent explicitly owned by a human, as shown on the full-MCP
// authorization page. Suspended Agents remain listed (and count toward quota)
// but cannot receive a new OAuth grant until the owner's entitlement recovers.
type OwnedAgent struct {
	Account
	Suspended bool
}

// AgentSelection is the human's explicit choice on a full-MCP authorization:
// either an existing Agent public id (agt_...) or CreateNew under the owner's
// remaining quota. Exactly one must be set. Source=agent pre-provisioned
// clients keep their legacy global binding and ignore this selection.
type AgentSelection struct {
	AgentPublicID string
	CreateNew     bool
}

// IsAgent reports whether the account is an agent (accounts.account_type=2).
func (a Account) IsAgent() bool { return a.AccountTypeDB == 2 }

// AgentProvision is the row set used when the human's first consent has to
// auto-create the paired Agent account. IDs are minted by the server (idgen /
// publicid) so the database stays free of id-generation policy.
type AgentProvision struct {
	AccountID   string
	PublicID    string
	Email       string
	DisplayName string
}

// Consent is the (agent, client, scope) grant plus the human who gave it.
type Consent struct {
	AccountID    string
	ActAccountID string
	ClientID     string
	Scope        string
}

// AuthorizationCode is one PKCE authorization code row.
type AuthorizationCode struct {
	CodeHash      string
	ClientID      string
	AccountID     string
	ActAccountID  string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	ExpiresAt     time.Time
	UsedAt        *time.Time
}

// Identity is one bound external OIDC identity (currently Google) for a human
// account. Subject is the provider-stable user id, never derived from email.
type Identity struct {
	Provider      string
	Subject       string
	AccountID     string
	Email         string
	EmailVerified bool
	Picture       string
	CreatedAt     time.Time
	LastLoginAt   *time.Time
}

// Token is one hashed access/refresh token row.
type Token struct {
	TokenHash      string
	TokenType      string
	AccountID      string
	ActAccountID   string
	ClientID       string
	Scope          string
	Audience       string
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	ReplacedByHash string
}

// Store is the authorization server's persistence port. The unit tests use an
// in-memory fake; production uses Postgres.
type Store interface {
	Ping(ctx context.Context) error

	FindClient(ctx context.Context, clientID string) (*Client, error)
	// CreateClient inserts a client created by RFC 7591 dynamic registration.
	CreateClient(ctx context.Context, client Client) error
	// UpsertClientMetadata stores metadata resolved from a CIMD document. It
	// never overwrites an Agent or DCR client.
	UpsertClientMetadata(ctx context.Context, client Client) error
	// EnsureAgentClient provisions the oauth_clients row for an already
	// authenticated Agent credential when it is missing. It is defense in depth
	// for rows created before registration/rotation became transactional
	// (migration 039 backfills the remaining ones) and never overwrites a
	// DCR/CIMD client.
	EnsureAgentClient(ctx context.Context, credential Credential) error
	FindCredential(ctx context.Context, clientID string) (*Credential, error)
	FindAccount(ctx context.Context, accountID string) (*Account, error)
	// FindHumanAccountByPublicID resolves the human behind the human login session
	// session cookie. Agent accounts never match.
	FindHumanAccountByPublicID(ctx context.Context, publicID string) (*Account, error)
	// FindAgentByEmail finds the paired Agent account for a normalized email.
	FindAgentByEmail(ctx context.Context, email string) (*Account, error)
	// ListOwnedAgents returns every Agent explicitly owned by a human, ordered
	// by ownership creation time then Agent account id. Only the current
	// owner's Agents are returned.
	ListOwnedAgents(ctx context.Context, ownerAccountID string) ([]OwnedAgent, error)
	// CountOwnedAgents counts the Agent identities explicitly owned by a human.
	CountOwnedAgents(ctx context.Context, ownerAccountID string) (int, error)
	// EffectiveAgentLimit returns freeQuota + active paid seats for the human
	// owner at now (agent_owner_entitlements, migration 055).
	EffectiveAgentLimit(ctx context.Context, ownerAccountID string, freeQuota int, now time.Time) (int, error)
	// IsAgentSuspended reports whether the Agent account (internal id or agt_
	// public id) is owned by a human and has agent_owners.suspended_at set.
	IsAgentSuspended(ctx context.Context, agentAccountID string) (bool, error)
	// IsOwnedAgent reports whether the Agent account is explicitly owned by a
	// human through agent_owners. Owned Agents are authorized by the human's
	// OAuth consent, so an optional profile email need not be verified.
	IsOwnedAgent(ctx context.Context, agentAccountID string) (bool, error)
	// UpsertAgentOwnerEntitlementAndReconcile applies one subscription grant for
	// a hum_ owner (idempotent replay returns current state; a new subscription
	// replaces the row) and reconciles agent_owners.suspended_at in the same
	// transaction: owned Agents ordered by created_at asc, agent_account_id asc,
	// the first freeQuota+effective_seats stay active, the rest suspended.
	UpsertAgentOwnerEntitlementAndReconcile(ctx context.Context, input AgentEntitlementInput, freeQuota int, now time.Time) (*AgentEntitlementResult, error)
	// FindAgentOwnerEntitlement reads the current entitlement and suspension
	// state for one hum_ owner without writing anything.
	FindAgentOwnerEntitlement(ctx context.Context, ownerPublicID string, freeQuota int, now time.Time) (*AgentEntitlementResult, error)

	// EnsureAgentAndSaveGrant atomically authorizes one Agent for the human's
	// OAuth grant of clientID and stores the code plus consent:
	//   - source=agent pre-provisioned clients reuse oauth_clients.account_id
	//     (or the legacy same-email Agent), keeping the legacy global binding;
	//   - DCR/CIMD clients use the human's explicit selection: either an Agent
	//     they own (verified inside the transaction) or, when CreateNew, a new
	//     owned Agent created under the per-human quota lock.
	// Authorizing an Agent revokes all of its previous OAuth access tokens,
	// refresh tokens and unredeemed authorization codes, removes its older
	// client bindings/consents, and makes this client its single active client.
	// A client that previously pointed at another Agent also terminates that
	// displaced Agent's OAuth session. Different humans never share an Agent.
	EnsureAgentAndSaveGrant(ctx context.Context, human Account, clientID string, freeQuota int, now time.Time, selection AgentSelection, provision AgentProvision, code AuthorizationCode, consent Consent) (*Account, error)
	// SaveHumanAuthorizationGrant atomically stores the authorization code and
	// consent for a mail-only human OAuth grant. account_id is the human account
	// itself and act_account_id is NULL; it never creates or mutates accounts,
	// profiles, agent_profiles, agent_owners, agent_client_bindings or any Agent
	// row. It fails with ErrNotFound when human is not a human account.
	SaveHumanAuthorizationGrant(ctx context.Context, human Account, code AuthorizationCode, consent Consent) error

	// SetAvatarURLIfEmpty stores an external avatar URL only when the human has
	// no avatar yet (no uploaded media and no URL). It never overwrites a
	// user-chosen avatar.
	SetAvatarURLIfEmpty(ctx context.Context, accountID, avatarURL string) error
	// FindIdentity looks up a bound OIDC identity by (provider, subject).
	FindIdentity(ctx context.Context, provider, subject string) (*Identity, error)
	// BindIdentity inserts a new binding; ErrConflict means the subject or the
	// (account, provider) pair is already bound.
	BindIdentity(ctx context.Context, identity Identity) error
	// TouchIdentity refreshes the email/picture snapshot and last_login_at after
	// a successful login.
	TouchIdentity(ctx context.Context, provider, subject, email string, emailVerified bool, picture string, at time.Time) error

	FindAuthorizationCode(ctx context.Context, codeHash string) (*AuthorizationCode, error)
	// ConsumeCodeAndSaveTokens atomically marks the code used and inserts the
	// issued token pair. It returns ErrNotFound when the code was already used or
	// expired.
	ConsumeCodeAndSaveTokens(ctx context.Context, codeHash string, now time.Time, tokens []Token) error

	SaveToken(ctx context.Context, token Token) error
	FindToken(ctx context.Context, tokenHash string) (*Token, error)
	// RotateTokens atomically revokes oldRefreshHash and inserts the new pair.
	RotateTokens(ctx context.Context, oldRefreshHash string, now time.Time, tokens []Token) error
	RevokeToken(ctx context.Context, tokenHash string, now time.Time) (bool, error)
}
