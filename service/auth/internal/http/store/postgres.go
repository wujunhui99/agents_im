package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Postgres is the production Store implementation. It owns the oauth_* tables
// and account_identities, plus read-only joins onto accounts / agent_credentials
// / auth_credentials / profiles (same identity domain). Human account rows are
// created through user.v1.User, never written here.
type Postgres struct {
	db *sql.DB
}

// NewPostgres opens the OAuth store against dsn.
func NewPostgres(dsn string) (*Postgres, error) {
	if dsn == "" {
		return nil, errors.New("oauth store: DataSource is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("oauth store: open postgres: %w", err)
	}
	return &Postgres{db: db}, nil
}

// Close releases the database handle.
func (p *Postgres) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	return p.db.Close()
}

// Ping checks database connectivity for the readiness probe.
func (p *Postgres) Ping(ctx context.Context) error {
	return p.db.PingContext(ctx)
}

func (p *Postgres) FindClient(ctx context.Context, clientID string) (*Client, error) {
	var (
		client       Client
		redirectJSON string
		grantJSON    string
		revokedAt    sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select client_id, coalesce(account_id, ''), client_name, redirect_uris::text, grant_types::text, scopes,
       token_endpoint_auth_method, coalesce(client_secret_hash, ''), coalesce(client_uri, ''),
       coalesce(logo_uri, ''), coalesce(software_id, ''), source, revoked_at
from oauth_clients
where client_id = $1`, clientID).Scan(
		&client.ClientID, &client.AccountID, &client.ClientName, &redirectJSON, &grantJSON, &client.Scopes,
		&client.TokenEndpointAuthMethod, &client.ClientSecretHash, &client.ClientURI,
		&client.LogoURI, &client.SoftwareID, &client.Source, &revokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find client: %w", err)
	}
	client.Revoked = revokedAt.Valid
	if err := json.Unmarshal([]byte(redirectJSON), &client.RedirectURIs); err != nil {
		return nil, fmt.Errorf("oauth store: decode redirect_uris: %w", err)
	}
	if err := json.Unmarshal([]byte(grantJSON), &client.GrantTypes); err != nil {
		return nil, fmt.Errorf("oauth store: decode grant_types: %w", err)
	}
	return &client, nil
}

// CreateClient inserts a DCR client. The global account_id column stays NULL:
// DCR clients are shared identifiers and their Agent bindings are tracked per
// human owner in agent_client_bindings.
func (p *Postgres) CreateClient(ctx context.Context, client Client) error {
	redirectJSON, grantJSON, err := encodeClientLists(client)
	if err != nil {
		return err
	}
	accountID := ""
	if client.Source == ClientSourceAgent {
		accountID = client.AccountID
	}
	if _, err := p.db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, client_uri, logo_uri, software_id, source)
values ($1, nullif($2, ''), $3, $4::jsonb, $5::jsonb, $6, $7, nullif($8, ''),
        nullif($9, ''), nullif($10, ''), nullif($11, ''), $12)`,
		client.ClientID, accountID, client.ClientName, redirectJSON, grantJSON, client.Scopes,
		client.TokenEndpointAuthMethod, client.ClientSecretHash, client.ClientURI,
		client.LogoURI, client.SoftwareID, client.Source); err != nil {
		return fmt.Errorf("oauth store: create client: %w", err)
	}
	return nil
}

// UpsertClientMetadata persists the metadata resolved from a CIMD document. The
// ON CONFLICT ... WHERE keeps Agent and DCR rows authoritative: a CIMD URL can
// never take over an existing client id.
func (p *Postgres) UpsertClientMetadata(ctx context.Context, client Client) error {
	redirectJSON, grantJSON, err := encodeClientLists(client)
	if err != nil {
		return err
	}
	accountID := ""
	if client.Source == ClientSourceAgent {
		accountID = client.AccountID
	}
	result, err := p.db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, client_uri, logo_uri, software_id, source)
values ($1, nullif($2, ''), $3, $4::jsonb, $5::jsonb, $6, $7, nullif($8, ''),
        nullif($9, ''), nullif($10, ''), nullif($11, ''), $12)
on conflict (client_id) do update
set account_id = null,
    client_name = excluded.client_name,
    redirect_uris = excluded.redirect_uris,
    grant_types = excluded.grant_types,
    scopes = excluded.scopes,
    token_endpoint_auth_method = excluded.token_endpoint_auth_method,
    client_uri = excluded.client_uri,
    logo_uri = excluded.logo_uri,
    software_id = excluded.software_id,
    source = excluded.source,
    updated_at = now()
where oauth_clients.source = 'cimd'`,
		client.ClientID, accountID, client.ClientName, redirectJSON, grantJSON, client.Scopes,
		client.TokenEndpointAuthMethod, client.ClientSecretHash, client.ClientURI,
		client.LogoURI, client.SoftwareID, client.Source)
	if err != nil {
		return fmt.Errorf("oauth store: upsert client metadata: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("oauth store: upsert client metadata: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("oauth store: client id %q is already registered with another source", client.ClientID)
	}
	return nil
}

// EnsureAgentClient inserts the source='agent' oauth_clients row for an
// authenticated agent credential when it does not exist yet. Registration and
// rotation write this row in the same transaction as agent_credentials, and
// migration 039 backfills older rows; this is defense in depth so a missed
// historical path cannot turn a client_credentials request into a foreign-key
// 500 on oauth_tokens.client_id.
//
// ON CONFLICT DO NOTHING keeps an existing Agent client (including its
// authorization_code redirect_uris/grant_types) and any DCR/CIMD row untouched.
func (p *Postgres) EnsureAgentClient(ctx context.Context, credential Credential) error {
	if _, err := p.db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, source, revoked_at)
values (
  $1, $2,
  coalesce((select display_name from profiles where account_id = $2), ''),
  '[]'::jsonb,
  '["client_credentials"]'::jsonb,
  $3,
  'client_secret_post',
  'agent',
  null
)
on conflict (client_id) do nothing`,
		credential.ClientID, credential.AccountID, credential.Scopes); err != nil {
		return fmt.Errorf("oauth store: ensure agent client: %w", err)
	}
	return nil
}

func encodeClientLists(client Client) (string, string, error) {
	redirectJSON, err := json.Marshal(client.RedirectURIs)
	if err != nil {
		return "", "", fmt.Errorf("oauth store: encode redirect_uris: %w", err)
	}
	grantJSON, err := json.Marshal(client.GrantTypes)
	if err != nil {
		return "", "", fmt.Errorf("oauth store: encode grant_types: %w", err)
	}
	return string(redirectJSON), string(grantJSON), nil
}

func (p *Postgres) FindCredential(ctx context.Context, clientID string) (*Credential, error) {
	var (
		credential Credential
		revokedAt  sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select client_id, account_id, secret_hash, scopes, revoked_at
from agent_credentials
where client_id = $1`, clientID).Scan(
		&credential.ClientID, &credential.AccountID, &credential.SecretHash, &credential.Scopes, &revokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find credential: %w", err)
	}
	credential.Revoked = revokedAt.Valid
	return &credential, nil
}

func (p *Postgres) FindAccount(ctx context.Context, accountID string) (*Account, error) {
	var (
		account     Account
		verifiedAt  sql.NullTime
		displayName sql.NullString
	)
	err := p.db.QueryRowContext(ctx, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, '')
from accounts a
left join profiles p on p.account_id = a.account_id
where a.account_id = $1`, accountID).Scan(
		&account.AccountID, &account.PublicID, &account.Email, &account.AccountTypeDB, &verifiedAt, &displayName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find account: %w", err)
	}
	account.EmailVerified = verifiedAt.Valid
	account.DisplayName = displayName.String
	return &account, nil
}

func (p *Postgres) FindHumanAccountByPublicID(ctx context.Context, publicID string) (*Account, error) {
	publicID = strings.TrimSpace(publicID)
	if publicID == "" {
		return nil, ErrNotFound
	}
	return findAccount(ctx, p.db, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, '')
from accounts a
left join profiles p on p.account_id = a.account_id
where a.public_id = $1 and a.account_type <> 2`, publicID)
}

func (p *Postgres) FindAgentByEmail(ctx context.Context, email string) (*Account, error) {
	return findAgentByEmail(ctx, p.db, email)
}

// ListOwnedAgents returns every Agent explicitly owned by a human, ordered by
// ownership creation time then Agent account id. Suspended Agents stay visible
// with Suspended=true so the authorization page can disable them explicitly.
func (p *Postgres) ListOwnedAgents(ctx context.Context, ownerAccountID string) ([]OwnedAgent, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if ownerAccountID == "" {
		return nil, nil
	}
	rows, err := p.db.QueryContext(ctx, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(pr.display_name, ''), o.suspended_at is not null
from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
left join profiles pr on pr.account_id = a.account_id
where o.owner_account_id = $1
order by o.created_at asc, o.agent_account_id asc`, ownerAccountID)
	if err != nil {
		return nil, fmt.Errorf("oauth store: list owned agents: %w", err)
	}
	defer rows.Close()
	var out []OwnedAgent
	for rows.Next() {
		var (
			agent      OwnedAgent
			verifiedAt sql.NullTime
		)
		if err := rows.Scan(
			&agent.AccountID, &agent.PublicID, &agent.Email, &agent.AccountTypeDB,
			&verifiedAt, &agent.DisplayName, &agent.Suspended,
		); err != nil {
			return nil, fmt.Errorf("oauth store: scan owned agent: %w", err)
		}
		agent.EmailVerified = verifiedAt.Valid
		out = append(out, agent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oauth store: iterate owned agents: %w", err)
	}
	return out, nil
}

// CountOwnedAgents counts the live Agent accounts explicitly owned by a human.
func (p *Postgres) CountOwnedAgents(ctx context.Context, ownerAccountID string) (int, error) {
	var count int
	if err := p.db.QueryRowContext(ctx, `
select count(*)
from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
where o.owner_account_id = $1`, ownerAccountID).Scan(&count); err != nil {
		return 0, fmt.Errorf("oauth store: count owned agents: %w", err)
	}
	return count, nil
}

// rowQuerier is satisfied by both *sql.DB and *sql.Tx.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func findAccount(ctx context.Context, q rowQuerier, query string, args ...any) (*Account, error) {
	var (
		account     Account
		verifiedAt  sql.NullTime
		displayName sql.NullString
	)
	err := q.QueryRowContext(ctx, query, args...).Scan(
		&account.AccountID, &account.PublicID, &account.Email, &account.AccountTypeDB, &verifiedAt, &displayName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find account: %w", err)
	}
	account.EmailVerified = verifiedAt.Valid
	account.DisplayName = displayName.String
	return &account, nil
}

func findAgentByEmail(ctx context.Context, q rowQuerier, email string) (*Account, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil, ErrNotFound
	}
	return findAccount(ctx, q, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, '')
from accounts a
left join profiles p on p.account_id = a.account_id
where a.account_type = 2 and a.email_normalized = $1
limit 1`, email)
}

func findAccountByID(ctx context.Context, q rowQuerier, accountID string) (*Account, error) {
	return findAccount(ctx, q, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, '')
from accounts a
left join profiles p on p.account_id = a.account_id
where a.account_id = $1
limit 1`, accountID)
}

// EnsureAgentAndSaveGrant runs in one transaction. It locks the oauth_clients
// row first, then:
//   - source=agent: reuses oauth_clients.account_id (legacy global pre-provisioned
//     client binding), falling back to the same-email legacy Agent;
//   - DCR/CIMD: locks the human owner, then honors the explicit selection: an
//     Agent owned by this human, or a new owned Agent created under the
//     per-human quota lock.
//
// Authorizing an Agent (and a client reassigned from another Agent) terminates
// that Agent's previous OAuth session: all access/refresh tokens and unredeemed
// authorization codes are revoked, older client bindings and consents are
// removed, and the new client becomes the Agent's single active client.
// oauth_clients.account_id is never written for DCR/CIMD clients.
func (p *Postgres) EnsureAgentAndSaveGrant(ctx context.Context, human Account, clientID string, freeQuota int, now time.Time, selection AgentSelection, provision AgentProvision, code AuthorizationCode, consent Consent) (*Account, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("oauth store: begin agent grant: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var boundAccountID sql.NullString
	var source string
	if err := tx.QueryRowContext(ctx, `
select coalesce(account_id, ''), source from oauth_clients where client_id = $1 for update`, clientID).
		Scan(&boundAccountID, &source); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("oauth store: lock oauth client: %w", ErrNotFound)
		}
		return nil, fmt.Errorf("oauth store: lock oauth client: %w", err)
	}

	var agent *Account
	if source == ClientSourceAgent {
		if boundAccountID.Valid && strings.TrimSpace(boundAccountID.String) != "" {
			agent, err = findAccountByID(ctx, tx, boundAccountID.String)
			if err != nil {
				return nil, fmt.Errorf("oauth store: load bound agent: %w", err)
			}
			if !agent.IsAgent() {
				return nil, fmt.Errorf("oauth store: client %q is bound to non-agent account", clientID)
			}
		} else {
			// Legacy pre-provisioned client without account_id: preserve the old
			// same-email pairing lookup and bind the global column.
			agent, err = findAgentByEmail(ctx, tx, human.Email)
			if err != nil {
				return nil, fmt.Errorf("oauth store: source=agent client %q has no bound agent: %w", clientID, err)
			}
			if _, err := tx.ExecContext(ctx, `
update oauth_clients set account_id = $2, updated_at = now()
where client_id = $1 and account_id is null`, clientID, agent.AccountID); err != nil {
				return nil, fmt.Errorf("oauth store: bind legacy agent client: %w", err)
			}
		}
	} else {
		// Serialize quota checks, Agent selection, and session transfer for one
		// human owner.
		var lockedOwner string
		if err := tx.QueryRowContext(ctx, `
select account_id from accounts where account_id = $1 and account_type <> 2 for update`,
			human.AccountID).Scan(&lockedOwner); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("oauth store: human owner not found: %w", ErrNotFound)
			}
			return nil, fmt.Errorf("oauth store: lock human owner: %w", err)
		}
		switch {
		case selection.CreateNew:
			if strings.TrimSpace(selection.AgentPublicID) != "" {
				return nil, errors.New("oauth store: select an existing Agent or create a new one, not both")
			}
			if provision.AccountID == "" || provision.PublicID == "" {
				return nil, errors.New("oauth store: agent provision ids are required")
			}
			var owned int
			if err := tx.QueryRowContext(ctx, `
select count(*) from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
where o.owner_account_id = $1`, human.AccountID).Scan(&owned); err != nil {
				return nil, fmt.Errorf("oauth store: count owned agents: %w", err)
			}
			// Re-check the paid entitlement inside the same transaction while the
			// human owner row is locked, so a concurrent subscription sync cannot
			// race a provision past the effective quota.
			var paidSeats int
			if err := tx.QueryRowContext(ctx, `
select coalesce((
  select agent_seats from agent_owner_entitlements
  where owner_account_id = $1 and status = 'active' and starts_at <= $2 and expires_at > $2
), 0)`, human.AccountID, now).Scan(&paidSeats); err != nil {
				return nil, fmt.Errorf("oauth store: read agent entitlement: %w", err)
			}
			limit := EffectiveAgentQuotaFromSeats(freeQuota, paidSeats)
			if owned >= limit {
				return nil, ErrAgentQuotaExceeded
			}
			// Owner-provisioned Agents have a blank email so one human can own
			// multiple Agents without colliding on the (kind,email) unique index
			// and without enabling email/password agent login.
			if _, err := tx.ExecContext(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, 2, '', null)`,
				provision.AccountID, provision.PublicID); err != nil {
				return nil, fmt.Errorf("oauth store: create agent account: %w", err)
			}
			displayName := strings.TrimSpace(provision.DisplayName)
			if displayName == "" {
				displayName = "Agent"
			}
			if _, err := tx.ExecContext(ctx, `
insert into profiles (account_id, display_name, name)
values ($1, $2, $2)
on conflict (account_id) do nothing`,
				provision.AccountID, displayName); err != nil {
				return nil, fmt.Errorf("oauth store: create agent profile: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `
insert into agent_profiles (account_id) values ($1)
on conflict (account_id) do nothing`, provision.AccountID); err != nil {
				return nil, fmt.Errorf("oauth store: create agent_profiles row: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`,
				provision.AccountID, human.AccountID); err != nil {
				return nil, fmt.Errorf("oauth store: create agent owner: %w", err)
			}
			agent = &Account{
				AccountID:     provision.AccountID,
				PublicID:      provision.PublicID,
				Email:         "",
				DisplayName:   displayName,
				AccountTypeDB: 2,
			}
		case strings.TrimSpace(selection.AgentPublicID) != "":
			selected, err := findOwnedAgentByPublicID(ctx, tx, human.AccountID, selection.AgentPublicID)
			if errors.Is(err, ErrNotFound) {
				return nil, ErrAgentNotOwned
			}
			if err != nil {
				return nil, err
			}
			agent = selected
		default:
			return nil, ErrAgentSelectionRequired
		}
	}

	// A resolved Agent that is already over its owner's effective quota must not
	// receive a new authorization code or consent, and must not have an existing
	// session revoked by a rejected request.
	var suspended bool
	if err := tx.QueryRowContext(ctx, `
select exists(
  select 1 from agent_owners
  where agent_account_id = $1 and suspended_at is not null
)`, agent.AccountID).Scan(&suspended); err != nil {
		return nil, fmt.Errorf("oauth store: check agent suspension: %w", err)
	}
	if suspended {
		return nil, ErrAgentSuspended
	}

	// The binding owner is the human for DCR/CIMD grants; for legacy
	// source=agent clients it is the Agent's explicit owner when one exists.
	bindingOwner := human.AccountID
	if source == ClientSourceAgent {
		var ownerID sql.NullString
		if err := tx.QueryRowContext(ctx, `
select owner_account_id from agent_owners where agent_account_id = $1`,
			agent.AccountID).Scan(&ownerID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("oauth store: read agent owner: %w", err)
		}
		bindingOwner = ownerID.String
	}
	var displacedAgentID string
	if strings.TrimSpace(bindingOwner) != "" {
		if err := tx.QueryRowContext(ctx, `
select agent_account_id from agent_client_bindings where owner_account_id = $1 and client_id = $2 for update`,
			bindingOwner, clientID).Scan(&displacedAgentID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("oauth store: read active client binding: %w", err)
		}
	}

	// Serialize session transfer for every affected Agent in a deterministic
	// order, then revoke the displaced Agent (if any) and the selected Agent.
	affected := []string{agent.AccountID}
	if displacedAgentID != "" && displacedAgentID != agent.AccountID {
		affected = append(affected, displacedAgentID)
	}
	sort.Strings(affected)
	for _, accountID := range affected {
		var locked string
		if err := tx.QueryRowContext(ctx, `
select account_id from accounts where account_id = $1 for update`, accountID).Scan(&locked); err != nil {
			return nil, fmt.Errorf("oauth store: lock affected agent: %w", err)
		}
	}
	if displacedAgentID != "" && displacedAgentID != agent.AccountID {
		if err := clearAgentOAuthSession(ctx, tx, displacedAgentID, now); err != nil {
			return nil, err
		}
	}
	if err := clearAgentOAuthSession(ctx, tx, agent.AccountID, now); err != nil {
		return nil, err
	}
	if strings.TrimSpace(bindingOwner) != "" {
		if _, err := tx.ExecContext(ctx, `
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id)
values ($1, $2, $3)`, bindingOwner, clientID, agent.AccountID); err != nil {
			return nil, fmt.Errorf("oauth store: set active client binding: %w", err)
		}
	}

	code.AccountID = agent.AccountID
	code.ActAccountID = human.AccountID
	if _, err := tx.ExecContext(ctx, `
insert into oauth_authorization_codes
  (code_hash, client_id, account_id, act_account_id, redirect_uri, code_challenge,
   code_challenge_method, scope, expires_at)
values ($1, $2, $3, nullif($4, ''), $5, $6, 'S256', $7, $8)`,
		code.CodeHash, code.ClientID, code.AccountID, code.ActAccountID, code.RedirectURI,
		code.CodeChallenge, code.Scope, code.ExpiresAt); err != nil {
		return nil, fmt.Errorf("oauth store: save authorization code: %w", err)
	}

	consent.AccountID = agent.AccountID
	consent.ActAccountID = human.AccountID
	if _, err := tx.ExecContext(ctx, `
insert into oauth_consents (account_id, act_account_id, client_id, scope)
values ($1, nullif($2, ''), $3, $4)
on conflict (account_id, client_id) do update
set scope = excluded.scope, act_account_id = excluded.act_account_id, updated_at = now()`,
		consent.AccountID, consent.ActAccountID, consent.ClientID, consent.Scope); err != nil {
		return nil, fmt.Errorf("oauth store: upsert consent: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("oauth store: commit agent grant: %w", err)
	}
	return agent, nil
}

// findOwnedAgentByPublicID resolves a public agt_ id only when the human owns
// that Agent. A missing/foreign Agent is ErrNotFound (callers report it as
// ErrAgentNotOwned without leaking another human's Agent).
func findOwnedAgentByPublicID(ctx context.Context, q rowQuerier, ownerAccountID, publicID string) (*Account, error) {
	publicID = strings.TrimSpace(publicID)
	if publicID == "" {
		return nil, ErrNotFound
	}
	return findAccount(ctx, q, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, '')
from accounts a
join agent_owners o on o.agent_account_id = a.account_id and o.owner_account_id = $1
left join profiles p on p.account_id = a.account_id
where a.public_id = $2 and a.account_type = 2
limit 1`, ownerAccountID, publicID)
}

// lockOAuthRows executes a SELECT ... FOR UPDATE that returns one text key per
// row and drains it, keeping the row locks until the surrounding transaction
// ends. It serializes a session transfer with in-flight code exchange or
// refresh rotation for the same Agent.
func lockOAuthRows(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return err
		}
	}
	return rows.Err()
}

// clearAgentOAuthSession revokes every OAuth credential for one Agent and
// removes its previous client bindings and consents. It must run inside the
// grant transaction after the Agent account row has been locked. Active
// refresh tokens and unused codes are locked first so a concurrent rotation or
// code exchange cannot commit new tokens after the revocation UPDATE.
func clearAgentOAuthSession(ctx context.Context, tx *sql.Tx, agentAccountID string, now time.Time) error {
	if err := lockOAuthRows(ctx, tx, `
select token_hash from oauth_tokens
where account_id = $1 and token_type = 'refresh' and revoked_at is null and expires_at > $2
for update`, agentAccountID, now); err != nil {
		return fmt.Errorf("oauth store: lock active refresh tokens: %w", err)
	}
	if err := lockOAuthRows(ctx, tx, `
select code_hash from oauth_authorization_codes
where account_id = $1 and used_at is null and expires_at > $2
for update`, agentAccountID, now); err != nil {
		return fmt.Errorf("oauth store: lock authorization codes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
update oauth_tokens set revoked_at = $2 where account_id = $1 and revoked_at is null`,
		agentAccountID, now); err != nil {
		return fmt.Errorf("oauth store: revoke agent tokens: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
update oauth_authorization_codes set used_at = $2 where account_id = $1 and used_at is null`,
		agentAccountID, now); err != nil {
		return fmt.Errorf("oauth store: invalidate agent authorization codes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
delete from agent_client_bindings where agent_account_id = $1`, agentAccountID); err != nil {
		return fmt.Errorf("oauth store: clear agent client bindings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
delete from oauth_consents where account_id = $1`, agentAccountID); err != nil {
		return fmt.Errorf("oauth store: clear agent consents: %w", err)
	}
	return nil
}

// SaveHumanAuthorizationGrant stores the authorization code and consent of a
// mail-only OAuth authorization in one transaction. The human is the grant
// subject (account_id), act_account_id stays NULL and no Agent-related row is
// created or touched.
func (p *Postgres) SaveHumanAuthorizationGrant(ctx context.Context, human Account, code AuthorizationCode, consent Consent) error {
	if strings.TrimSpace(human.AccountID) == "" {
		return errors.New("oauth store: human account id is required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("oauth store: begin human grant: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var locked string
	if err := tx.QueryRowContext(ctx, `
select account_id from accounts where account_id = $1 and account_type <> 2 for update`,
		human.AccountID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("oauth store: human account not found: %w", ErrNotFound)
		}
		return fmt.Errorf("oauth store: lock human account: %w", err)
	}

	code.AccountID = human.AccountID
	code.ActAccountID = ""
	if _, err := tx.ExecContext(ctx, `
insert into oauth_authorization_codes
  (code_hash, client_id, account_id, act_account_id, redirect_uri, code_challenge,
   code_challenge_method, scope, expires_at)
values ($1, $2, $3, nullif($4, ''), $5, $6, 'S256', $7, $8)`,
		code.CodeHash, code.ClientID, code.AccountID, code.ActAccountID, code.RedirectURI,
		code.CodeChallenge, code.Scope, code.ExpiresAt); err != nil {
		return fmt.Errorf("oauth store: save human authorization code: %w", err)
	}

	consent.AccountID = human.AccountID
	consent.ActAccountID = ""
	if _, err := tx.ExecContext(ctx, `
insert into oauth_consents (account_id, act_account_id, client_id, scope)
values ($1, nullif($2, ''), $3, $4)
on conflict (account_id, client_id) do update
set scope = excluded.scope, act_account_id = excluded.act_account_id, updated_at = now()`,
		consent.AccountID, consent.ActAccountID, consent.ClientID, consent.Scope); err != nil {
		return fmt.Errorf("oauth store: upsert human consent: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("oauth store: commit human grant: %w", err)
	}
	return nil
}

func (p *Postgres) FindAuthorizationCode(ctx context.Context, codeHash string) (*AuthorizationCode, error) {
	var (
		code   AuthorizationCode
		usedAt sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select code_hash, client_id, account_id, coalesce(act_account_id, ''), redirect_uri, code_challenge,
       scope, expires_at, used_at
from oauth_authorization_codes
where code_hash = $1`, codeHash).Scan(
		&code.CodeHash, &code.ClientID, &code.AccountID, &code.ActAccountID, &code.RedirectURI,
		&code.CodeChallenge, &code.Scope, &code.ExpiresAt, &usedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find authorization code: %w", err)
	}
	if usedAt.Valid {
		code.UsedAt = &usedAt.Time
	}
	return &code, nil
}

func (p *Postgres) ConsumeCodeAndSaveTokens(ctx context.Context, codeHash string, now time.Time, tokens []Token) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("oauth store: begin code exchange: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
update oauth_authorization_codes
set used_at = $2
where code_hash = $1 and used_at is null and expires_at > $2`, codeHash, now)
	if err != nil {
		return fmt.Errorf("oauth store: consume authorization code: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("oauth store: consume authorization code: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	if err := insertTokens(ctx, tx, tokens); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("oauth store: commit code exchange: %w", err)
	}
	return nil
}

func (p *Postgres) SaveToken(ctx context.Context, token Token) error {
	if _, err := p.db.ExecContext(ctx, `
insert into oauth_tokens
  (token_hash, token_type, account_id, act_account_id, client_id, scope, audience, expires_at)
values ($1, $2, $3, nullif($4, ''), $5, $6, $7, $8)`,
		token.TokenHash, token.TokenType, token.AccountID, token.ActAccountID, token.ClientID,
		token.Scope, token.Audience, token.ExpiresAt); err != nil {
		return fmt.Errorf("oauth store: save token: %w", err)
	}
	return nil
}

func (p *Postgres) FindToken(ctx context.Context, tokenHash string) (*Token, error) {
	var (
		token     Token
		revokedAt sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select token_hash, token_type, account_id, coalesce(act_account_id, ''), client_id, scope,
       audience, expires_at, revoked_at, coalesce(replaced_by_hash, '')
from oauth_tokens
where token_hash = $1`, tokenHash).Scan(
		&token.TokenHash, &token.TokenType, &token.AccountID, &token.ActAccountID, &token.ClientID,
		&token.Scope, &token.Audience, &token.ExpiresAt, &revokedAt, &token.ReplacedByHash,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find token: %w", err)
	}
	if revokedAt.Valid {
		token.RevokedAt = &revokedAt.Time
	}
	return &token, nil
}

func (p *Postgres) RotateTokens(ctx context.Context, oldRefreshHash string, now time.Time, tokens []Token) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("oauth store: begin refresh rotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The replacement chain mirrors the new access token hash so operators can
	// follow a rotation without storing any plaintext.
	replacedBy := ""
	if len(tokens) > 0 {
		replacedBy = tokens[0].TokenHash
	}
	result, err := tx.ExecContext(ctx, `
update oauth_tokens
set revoked_at = $2, replaced_by_hash = nullif($3, '')
where token_hash = $1 and token_type = 'refresh' and revoked_at is null and expires_at > $2`,
		oldRefreshHash, now, replacedBy)
	if err != nil {
		return fmt.Errorf("oauth store: rotate refresh token: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("oauth store: rotate refresh token: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	if err := insertTokens(ctx, tx, tokens); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("oauth store: commit refresh rotation: %w", err)
	}
	return nil
}

func (p *Postgres) RevokeToken(ctx context.Context, tokenHash string, now time.Time) (bool, error) {
	result, err := p.db.ExecContext(ctx, `
update oauth_tokens
set revoked_at = $2
where token_hash = $1 and revoked_at is null`, tokenHash, now)
	if err != nil {
		return false, fmt.Errorf("oauth store: revoke token: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("oauth store: revoke token: %w", err)
	}
	return affected > 0, nil
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertTokens(ctx context.Context, tx execer, tokens []Token) error {
	for _, token := range tokens {
		if _, err := tx.ExecContext(ctx, `
insert into oauth_tokens
  (token_hash, token_type, account_id, act_account_id, client_id, scope, audience, expires_at)
values ($1, $2, $3, nullif($4, ''), $5, $6, $7, $8)`,
			token.TokenHash, token.TokenType, token.AccountID, token.ActAccountID, token.ClientID,
			token.Scope, token.Audience, token.ExpiresAt); err != nil {
			return fmt.Errorf("oauth store: insert token: %w", err)
		}
	}
	return nil
}

// FindIdentity returns the binding for (provider, subject).
// SetAvatarURLIfEmpty fills profiles.avatar_url only when no avatar is set.
func (p *Postgres) SetAvatarURLIfEmpty(ctx context.Context, accountID, avatarURL string) error {
	if strings.TrimSpace(avatarURL) == "" {
		return nil
	}
	_, err := p.db.ExecContext(ctx, `
update profiles
set avatar_url = $2, updated_at = now()
where account_id = $1
  and coalesce(avatar_url, '') = ''
  and (avatar_media_id is null or avatar_media_id = 0)`, accountID, avatarURL)
	return err
}

func (p *Postgres) FindIdentity(ctx context.Context, provider, subject string) (*Identity, error) {
	var (
		identity    Identity
		lastLoginAt sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select provider, subject, account_id, email, email_verified, picture, created_at, last_login_at
from account_identities
where provider = $1 and subject = $2`, provider, subject).Scan(
		&identity.Provider, &identity.Subject, &identity.AccountID, &identity.Email,
		&identity.EmailVerified, &identity.Picture, &identity.CreatedAt, &lastLoginAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find identity: %w", err)
	}
	if lastLoginAt.Valid {
		value := lastLoginAt.Time
		identity.LastLoginAt = &value
	}
	return &identity, nil
}

// BindIdentity inserts a binding. A unique violation (same subject or same
// account+provider already bound) is reported as ErrConflict so the caller can
// re-read instead of racing.
func (p *Postgres) BindIdentity(ctx context.Context, identity Identity) error {
	createdAt := identity.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	var lastLoginAt any
	if identity.LastLoginAt != nil {
		lastLoginAt = *identity.LastLoginAt
	}
	_, err := p.db.ExecContext(ctx, `
insert into account_identities
  (provider, subject, account_id, email, email_verified, picture, created_at, last_login_at)
values ($1, $2, $3, $4, $5, $6, $7, $8)`,
		identity.Provider, identity.Subject, identity.AccountID, identity.Email,
		identity.EmailVerified, identity.Picture, createdAt, lastLoginAt)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return fmt.Errorf("oauth store: bind identity: %w", err)
	}
	return nil
}

// TouchIdentity refreshes the mutable snapshot columns after a login.
func (p *Postgres) TouchIdentity(ctx context.Context, provider, subject, email string, emailVerified bool, picture string, at time.Time) error {
	result, err := p.db.ExecContext(ctx, `
update account_identities
set email = $1, email_verified = $2, picture = $3, last_login_at = $4
where provider = $5 and subject = $6`,
		email, emailVerified, picture, at, provider, subject)
	if err != nil {
		return fmt.Errorf("oauth store: touch identity: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("oauth store: touch identity rows: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}
