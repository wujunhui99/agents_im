package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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

// CreateClient inserts a DCR client. account_id is empty until an Agent
// authorizes it, so it is written as NULL.
func (p *Postgres) CreateClient(ctx context.Context, client Client) error {
	redirectJSON, grantJSON, err := encodeClientLists(client)
	if err != nil {
		return err
	}
	if _, err := p.db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, client_uri, logo_uri, software_id, source)
values ($1, nullif($2, ''), $3, $4::jsonb, $5::jsonb, $6, $7, nullif($8, ''),
        nullif($9, ''), nullif($10, ''), nullif($11, ''), $12)`,
		client.ClientID, client.AccountID, client.ClientName, redirectJSON, grantJSON, client.Scopes,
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
	result, err := p.db.ExecContext(ctx, `
insert into oauth_clients
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, client_secret_hash, client_uri, logo_uri, software_id, source)
values ($1, nullif($2, ''), $3, $4::jsonb, $5::jsonb, $6, $7, nullif($8, ''),
        nullif($9, ''), nullif($10, ''), nullif($11, ''), $12)
on conflict (client_id) do update
set client_name = excluded.client_name,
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
		client.ClientID, client.AccountID, client.ClientName, redirectJSON, grantJSON, client.Scopes,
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

func (p *Postgres) FindAgentLogin(ctx context.Context, email string) (*AgentLogin, error) {
	var (
		login      AgentLogin
		verifiedAt sql.NullTime
		display    sql.NullString
	)
	err := p.db.QueryRowContext(ctx, `
select a.account_id, a.public_id, a.email_normalized, a.account_type, a.email_verified_at,
       coalesce(p.display_name, ''), c.password_hash, c.password_algo
from accounts a
join auth_credentials c on c.account_id = a.account_id
left join profiles p on p.account_id = a.account_id
where a.account_type = 2 and a.email_normalized = lower(btrim($1))
limit 1`, email).Scan(
		&login.AccountID, &login.PublicID, &login.Email, &login.AccountTypeDB, &verifiedAt,
		&display, &login.PasswordHash, &login.PasswordAlgo,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: find agent login: %w", err)
	}
	login.EmailVerified = verifiedAt.Valid
	login.DisplayName = display.String
	return &login, nil
}

func (p *Postgres) UpsertConsent(ctx context.Context, accountID, clientID, scopes string) error {
	_, err := p.db.ExecContext(ctx, `
insert into oauth_consents (account_id, client_id, scope)
values ($1, $2, $3)
on conflict (account_id, client_id) do update
set scope = excluded.scope, updated_at = now()`, accountID, clientID, scopes)
	if err != nil {
		return fmt.Errorf("oauth store: upsert consent: %w", err)
	}
	return nil
}

func (p *Postgres) SaveAuthorizationCode(ctx context.Context, code AuthorizationCode) error {
	_, err := p.db.ExecContext(ctx, `
insert into oauth_authorization_codes
  (code_hash, client_id, account_id, redirect_uri, code_challenge, code_challenge_method, scope, expires_at)
values ($1, $2, $3, $4, $5, 'S256', $6, $7)`,
		code.CodeHash, code.ClientID, code.AccountID, code.RedirectURI, code.CodeChallenge, code.Scope, code.ExpiresAt)
	if err != nil {
		return fmt.Errorf("oauth store: save authorization code: %w", err)
	}
	return nil
}

func (p *Postgres) FindAuthorizationCode(ctx context.Context, codeHash string) (*AuthorizationCode, error) {
	var (
		code   AuthorizationCode
		usedAt sql.NullTime
	)
	err := p.db.QueryRowContext(ctx, `
select code_hash, client_id, account_id, redirect_uri, code_challenge, scope, expires_at, used_at
from oauth_authorization_codes
where code_hash = $1`, codeHash).Scan(
		&code.CodeHash, &code.ClientID, &code.AccountID, &code.RedirectURI, &code.CodeChallenge,
		&code.Scope, &code.ExpiresAt, &usedAt,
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
  (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, $2, $3, $4, $5, $6, $7)`,
		token.TokenHash, token.TokenType, token.AccountID, token.ClientID,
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
select token_hash, token_type, account_id, client_id, scope, audience, expires_at, revoked_at, coalesce(replaced_by_hash, '')
from oauth_tokens
where token_hash = $1`, tokenHash).Scan(
		&token.TokenHash, &token.TokenType, &token.AccountID, &token.ClientID, &token.Scope,
		&token.Audience, &token.ExpiresAt, &revokedAt, &token.ReplacedByHash,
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
  (token_hash, token_type, account_id, client_id, scope, audience, expires_at)
values ($1, $2, $3, $4, $5, $6, $7)`,
			token.TokenHash, token.TokenType, token.AccountID, token.ClientID,
			token.Scope, token.Audience, token.ExpiresAt); err != nil {
			return fmt.Errorf("oauth store: insert token: %w", err)
		}
	}
	return nil
}

// FindIdentity returns the binding for (provider, subject).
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
