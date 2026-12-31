// Package store is the PostgreSQL adapter for the mailbox service. All SQL is
// parameterized and fully qualifies the dedicated mail schema, so the service
// never depends on search_path or shares tables with other bounded contexts.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const (
	maxPoolConns = 10
	minPoolConns = 2
)

// PostgresStore implements service.Store with pgx v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

var _ service.Store = (*PostgresStore)(nil)

// NewPostgresStore opens a bounded connection pool and verifies connectivity.
// DSN parse errors are intentionally not wrapped: pgx can echo a malformed DSN,
// which may contain a password. The caller only sees a generic message.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("mailbox: DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("mailbox: DATABASE_URL is not a valid PostgreSQL DSN")
	}
	cfg.MaxConns = maxPoolConns
	cfg.MinConns = minPoolConns
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "mailbox"
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("mailbox: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("mailbox: ping postgres: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

// Close releases all pooled connections.
func (s *PostgresStore) Close() {
	if s == nil || s.pool == nil {
		return
	}
	s.pool.Close()
}

// Ping checks database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("mailbox: store is not configured")
	}
	return s.pool.Ping(ctx)
}

const mailboxColumns = `id, agent_id, address, prefix, domain, is_primary, is_free, coalesce(org_id, ''), created_at`

// querier is satisfied by both pgxpool.Pool and pgx.Tx so the same scoped
// queries can run inside and outside a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func scanMailbox(row pgx.Row) (service.Mailbox, error) {
	var mailbox service.Mailbox
	err := row.Scan(
		&mailbox.ID,
		&mailbox.AgentID,
		&mailbox.Address,
		&mailbox.Prefix,
		&mailbox.Domain,
		&mailbox.IsPrimary,
		&mailbox.IsFree,
		&mailbox.OrgID,
		&mailbox.CreatedAt,
	)
	return mailbox, err
}

func queryMailboxesByAgent(ctx context.Context, q querier, agentID string) ([]service.Mailbox, error) {
	rows, err := q.Query(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where agent_id = $1
order by is_primary desc, created_at asc, id asc`, agentID)
	if err != nil {
		return nil, fmt.Errorf("query mailboxes by agent: %w", err)
	}
	defer rows.Close()
	mailboxes := make([]service.Mailbox, 0)
	for rows.Next() {
		mailbox, err := scanMailbox(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mailbox by agent: %w", err)
		}
		mailboxes = append(mailboxes, mailbox)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mailboxes by agent: %w", err)
	}
	return mailboxes, nil
}

func queryMailboxByAgentAndAddress(ctx context.Context, q querier, agentID, address string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(q.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where agent_id = $1 and address = $2`, agentID, address))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by agent and address: %w", err)
	}
	return mailbox, true, nil
}

func queryMailboxByAddress(ctx context.Context, q querier, address string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(q.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where address = $1`, address))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by address: %w", err)
	}
	return mailbox, true, nil
}

func insertMailbox(ctx context.Context, q querier, mailbox service.Mailbox) (service.Mailbox, bool, error) {
	created, err := scanMailbox(q.QueryRow(ctx, `
insert into mail.mailboxes (agent_id, address, prefix, domain, is_primary, is_free)
values ($1, $2, $3, $4, $5, $6)
on conflict do nothing
returning `+mailboxColumns, mailbox.AgentID, mailbox.Address, mailbox.Prefix, mailbox.Domain, mailbox.IsPrimary, mailbox.IsFree))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("insert mailbox: %w", err)
	}
	return created, true, nil
}

// GetMailboxByAgent returns the Agent's primary mailbox.
func (s *PostgresStore) GetMailboxByAgent(ctx context.Context, agentID string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where agent_id = $1 and is_primary`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query primary mailbox by agent: %w", err)
	}
	return mailbox, true, nil
}

// ListMailboxesByAgent returns all of the Agent's mailboxes in retention
// order: primary first, then created_at, id ascending.
func (s *PostgresStore) ListMailboxesByAgent(ctx context.Context, agentID string) ([]service.Mailbox, error) {
	return queryMailboxesByAgent(ctx, s.pool, agentID)
}

// GetMailboxByID returns one mailbox only when it belongs to agentID.
func (s *PostgresStore) GetMailboxByID(ctx context.Context, agentID string, mailboxID uuid.UUID) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where agent_id = $1 and id = $2`, agentID, mailboxID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by id: %w", err)
	}
	return mailbox, true, nil
}

// ListMailboxesByOrganization returns every mailbox assigned to orgID in
// retention order. The caller has already verified organization membership.
func (s *PostgresStore) ListMailboxesByOrganization(ctx context.Context, orgID string) ([]service.Mailbox, error) {
	rows, err := s.pool.Query(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where org_id = $1
order by is_primary desc, created_at asc, id asc`, orgID)
	if err != nil {
		return nil, fmt.Errorf("query mailboxes by organization: %w", err)
	}
	defer rows.Close()
	mailboxes := make([]service.Mailbox, 0)
	for rows.Next() {
		mailbox, err := scanMailbox(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mailbox by organization: %w", err)
		}
		mailboxes = append(mailboxes, mailbox)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mailboxes by organization: %w", err)
	}
	return mailboxes, nil
}

// GetMailboxByOrganizationAndID returns one mailbox only when it is assigned to
// orgID. A mailbox assigned to another organization (or none) is not found.
func (s *PostgresStore) GetMailboxByOrganizationAndID(ctx context.Context, orgID string, mailboxID uuid.UUID) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where org_id = $1 and id = $2`, orgID, mailboxID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by organization and id: %w", err)
	}
	return mailbox, true, nil
}

// SetMailboxOrganization sets (or clears, when orgID is empty) the single
// owning organization of one mailbox owned by agentID. found=false covers both
// an unknown id and a mailbox owned by another Agent.
func (s *PostgresStore) SetMailboxOrganization(ctx context.Context, agentID string, mailboxID uuid.UUID, orgID string) (service.Mailbox, bool, error) {
	updated, err := scanMailbox(s.pool.QueryRow(ctx, `
update mail.mailboxes
set org_id = nullif($3, '')
where agent_id = $1 and id = $2
returning `+mailboxColumns, agentID, mailboxID, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("set mailbox organization: %w", err)
	}
	return updated, true, nil
}

// MailboxesByAddresses resolves already-normalized addresses to claimed
// mailboxes, regardless of the current allowed-domain configuration. Missing
// addresses are simply absent from the result map.
func (s *PostgresStore) MailboxesByAddresses(ctx context.Context, addresses []string) (map[string]service.Mailbox, error) {
	result := make(map[string]service.Mailbox, len(addresses))
	if len(addresses) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where address = any($1::text[])`, addresses)
	if err != nil {
		return nil, fmt.Errorf("query mailboxes by address: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		mailbox, err := scanMailbox(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mailbox by address: %w", err)
		}
		result[mailbox.Address] = mailbox
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mailboxes by address: %w", err)
	}
	return result, nil
}

// quotaTx adapts a pgx transaction to service.QuotaTx.
type quotaTx struct {
	tx pgx.Tx
}

var _ service.QuotaTx = (*quotaTx)(nil)

func (q *quotaTx) ListMailboxesByAgent(ctx context.Context, agentID string) ([]service.Mailbox, error) {
	return queryMailboxesByAgent(ctx, q.tx, agentID)
}

func (q *quotaTx) ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]service.Mailbox, error) {
	return queryMailboxesByOwner(ctx, q.tx, ownerAccountID)
}

func (q *quotaTx) GetMailboxByAgentAndAddress(ctx context.Context, agentID, address string) (service.Mailbox, bool, error) {
	return queryMailboxByAgentAndAddress(ctx, q.tx, agentID, address)
}

func (q *quotaTx) GetMailboxByAddress(ctx context.Context, address string) (service.Mailbox, bool, error) {
	return queryMailboxByAddress(ctx, q.tx, address)
}

func (q *quotaTx) ListQuotaGrants(ctx context.Context, agentID string) ([]service.QuotaGrant, error) {
	return queryQuotaGrants(ctx, q.tx, agentID)
}

func (q *quotaTx) InsertMailbox(ctx context.Context, mailbox service.Mailbox) (service.Mailbox, bool, error) {
	return insertMailbox(ctx, q.tx, mailbox)
}

func (q *quotaTx) LoadOwnerQuotaState(ctx context.Context, ownerAccountID string) (service.OwnerQuotaState, error) {
	return loadOwnerQuotaState(ctx, q.tx, ownerAccountID)
}

// resolveAgentOwner performs a read-only lookup of the explicit human owner of
// an Agent via P0's public.accounts + public.agent_owners tables (migration
// 049). An Agent without an owner row (standalone/legacy) returns an empty
// owner id, preserving the legacy per-Agent quota behavior. This service never
// writes ownership state.
func resolveAgentOwner(ctx context.Context, q querier, agentID string) (string, error) {
	var ownerAccountID string
	err := q.QueryRow(ctx, `
select o.owner_account_id
from accounts a
join agent_owners o on o.agent_account_id = a.account_id
where (a.public_id = $1 or a.account_id = $1)
  and a.account_type = 2
limit 1`, agentID).Scan(&ownerAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("query agent owner: %w", err)
	}
	return ownerAccountID, nil
}

// queryMailboxesByOwner returns every mailbox owned by any Agent of
// ownerAccountID. It is a read-only join against identity-owned tables; no
// ownership state is copied into the mail schema.
func queryMailboxesByOwner(ctx context.Context, q querier, ownerAccountID string) ([]service.Mailbox, error) {
	rows, err := q.Query(ctx, `
select m.id, m.agent_id, m.address, m.prefix, m.domain, m.is_primary, m.is_free, coalesce(m.org_id, ''), m.created_at
from mail.mailboxes m
join accounts a on (a.public_id = m.agent_id or a.account_id = m.agent_id) and a.account_type = 2
join agent_owners o on o.agent_account_id = a.account_id
where o.owner_account_id = $1
order by m.agent_id asc, m.is_primary desc, m.created_at asc, m.id asc`, ownerAccountID)
	if err != nil {
		return nil, fmt.Errorf("query mailboxes by owner: %w", err)
	}
	defer rows.Close()
	mailboxes := make([]service.Mailbox, 0)
	for rows.Next() {
		mailbox, err := scanMailbox(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mailbox by owner: %w", err)
		}
		mailboxes = append(mailboxes, mailbox)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mailboxes by owner: %w", err)
	}
	return mailboxes, nil
}

// ClaimMailbox runs fn in one transaction after resolving the Agent's owner,
// serializing claims across all owned Agents of the same human with a
// transaction-scoped advisory lock, lazily creating the Agent's quota_subjects
// row with the correct base quantity (1 for a new owned Agent, the configured
// legacy value for an ownerless Agent) and locking that row FOR UPDATE. Any fn
// error rolls everything back. The address unique constraint remains the final
// arbiter across unrelated owners.
func (s *PostgresStore) ClaimMailbox(ctx context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int, fn func(ctx context.Context, tx service.QuotaTx, subject service.QuotaSubject, ownerAccountID string) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin claim transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ownerAccountID, err := resolveAgentOwner(ctx, tx, agentID)
	if err != nil {
		return err
	}
	if ownerAccountID != "" {
		// Per-owner serialization point for the user-level free pool. The key
		// is namespace-prefixed and hashed to bigint; collisions only add
		// harmless extra serialization. The lock is released at commit/rollback.
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "mailbox:owner_free_pool:"+ownerAccountID); err != nil {
			return fmt.Errorf("lock owner free pool: %w", err)
		}
	}
	baseQuantity := legacyBaseQuantity
	if ownerAccountID != "" {
		baseQuantity = ownedBaseQuantity
	}
	if _, err := tx.Exec(ctx, `
insert into mail.quota_subjects (agent_id, base_quantity)
values ($1, $2)
on conflict (agent_id) do nothing`, agentID, baseQuantity); err != nil {
		return fmt.Errorf("ensure quota subject: %w", err)
	}
	subject, err := scanQuotaSubject(tx.QueryRow(ctx, `
select agent_id, base_quantity, created_at, updated_at
from mail.quota_subjects
where agent_id = $1
for update`, agentID))
	if err != nil {
		return fmt.Errorf("lock quota subject: %w", err)
	}
	if err := fn(ctx, &quotaTx{tx: tx}, subject, ownerAccountID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit claim transaction: %w", err)
	}
	return nil
}

// GetQuotaSubject reads the persisted free-capacity row without creating it.
func (s *PostgresStore) GetQuotaSubject(ctx context.Context, agentID string) (service.QuotaSubject, bool, error) {
	subject, err := scanQuotaSubject(s.pool.QueryRow(ctx, `
select agent_id, base_quantity, created_at, updated_at
from mail.quota_subjects
where agent_id = $1`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.QuotaSubject{}, false, nil
	}
	if err != nil {
		return service.QuotaSubject{}, false, fmt.Errorf("query quota subject: %w", err)
	}
	return subject, true, nil
}

// EnsureQuotaSubject lazily creates the Agent's row with the correct base
// quantity when it does not exist yet (1 for an owned Agent, the legacy
// configured value for an ownerless Agent), then returns the persisted row. An
// existing row keeps its original base_quantity (grandfathered).
func (s *PostgresStore) EnsureQuotaSubject(ctx context.Context, agentID string, legacyBaseQuantity, ownedBaseQuantity int) (service.QuotaSubject, error) {
	ownerAccountID, err := resolveAgentOwner(ctx, s.pool, agentID)
	if err != nil {
		return service.QuotaSubject{}, err
	}
	baseQuantity := legacyBaseQuantity
	if ownerAccountID != "" {
		baseQuantity = ownedBaseQuantity
	}
	if _, err := s.pool.Exec(ctx, `
insert into mail.quota_subjects (agent_id, base_quantity)
values ($1, $2)
on conflict (agent_id) do nothing`, agentID, baseQuantity); err != nil {
		return service.QuotaSubject{}, fmt.Errorf("ensure quota subject: %w", err)
	}
	subject, found, err := s.GetQuotaSubject(ctx, agentID)
	if err != nil {
		return service.QuotaSubject{}, err
	}
	if !found {
		return service.QuotaSubject{}, errors.New("quota subject missing after ensure")
	}
	return subject, nil
}

func scanQuotaSubject(row pgx.Row) (service.QuotaSubject, error) {
	var subject service.QuotaSubject
	err := row.Scan(&subject.AgentID, &subject.BaseQuantity, &subject.CreatedAt, &subject.UpdatedAt)
	return subject, err
}

const grantColumns = `grant_id, agent_id, quantity, source, order_id, order_line_id,
buyer_account_id, starts_at, expires_at, revoked_at, reason, idempotency_key, created_at`

func scanQuotaGrant(row pgx.Row) (service.QuotaGrant, error) {
	var grant service.QuotaGrant
	var buyerAccountID, reason *string
	err := row.Scan(
		&grant.GrantID,
		&grant.AgentID,
		&grant.Quantity,
		&grant.Source,
		&grant.OrderID,
		&grant.OrderLineID,
		&buyerAccountID,
		&grant.StartsAt,
		&grant.ExpiresAt,
		&grant.RevokedAt,
		&reason,
		&grant.IdempotencyKey,
		&grant.CreatedAt,
	)
	if buyerAccountID != nil {
		grant.BuyerAccountID = *buyerAccountID
	}
	if reason != nil {
		grant.Reason = *reason
	}
	return grant, err
}

func queryQuotaGrants(ctx context.Context, q querier, agentID string) ([]service.QuotaGrant, error) {
	rows, err := q.Query(ctx, `
select `+grantColumns+`
from mail.quota_grants
where agent_id = $1
order by created_at asc, grant_id asc`, agentID)
	if err != nil {
		return nil, fmt.Errorf("query quota grants: %w", err)
	}
	defer rows.Close()
	grants := make([]service.QuotaGrant, 0)
	for rows.Next() {
		grant, err := scanQuotaGrant(rows)
		if err != nil {
			return nil, fmt.Errorf("scan quota grant: %w", err)
		}
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quota grants: %w", err)
	}
	return grants, nil
}

const ownerPlanColumns = `owner_account_id, subscription_id, mailbox_seats, status,
starts_at, expires_at, idempotency_key, updated_at`

func scanOwnerPlanEntitlement(row pgx.Row) (service.OwnerPlanEntitlement, error) {
	var entitlement service.OwnerPlanEntitlement
	err := row.Scan(
		&entitlement.OwnerAccountID,
		&entitlement.SubscriptionID,
		&entitlement.MailboxSeats,
		&entitlement.Status,
		&entitlement.StartsAt,
		&entitlement.ExpiresAt,
		&entitlement.IdempotencyKey,
		&entitlement.UpdatedAt,
	)
	return entitlement, err
}

func queryOwnerPlanByOwner(ctx context.Context, q querier, ownerAccountID string) (service.OwnerPlanEntitlement, bool, error) {
	entitlement, err := scanOwnerPlanEntitlement(q.QueryRow(ctx, `
select `+ownerPlanColumns+`
from mail.owner_plan_entitlements
where owner_account_id = $1`, ownerAccountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.OwnerPlanEntitlement{}, false, nil
	}
	if err != nil {
		return service.OwnerPlanEntitlement{}, false, fmt.Errorf("query owner plan entitlement: %w", err)
	}
	return entitlement, true, nil
}

func queryOwnerPlanByIdempotencyKey(ctx context.Context, q querier, key string) (service.OwnerPlanEntitlement, bool, error) {
	entitlement, err := scanOwnerPlanEntitlement(q.QueryRow(ctx, `
select `+ownerPlanColumns+`
from mail.owner_plan_entitlements
where idempotency_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.OwnerPlanEntitlement{}, false, nil
	}
	if err != nil {
		return service.OwnerPlanEntitlement{}, false, fmt.Errorf("query owner plan entitlement by idempotency key: %w", err)
	}
	return entitlement, true, nil
}

func upsertOwnerPlanEntitlement(ctx context.Context, q querier, entitlement service.OwnerPlanEntitlement) (service.OwnerPlanEntitlement, error) {
	saved, err := scanOwnerPlanEntitlement(q.QueryRow(ctx, `
insert into mail.owner_plan_entitlements (
  owner_account_id, subscription_id, mailbox_seats, status,
  starts_at, expires_at, idempotency_key, updated_at
)
values ($1, $2, $3, $4, $5, $6, $7, now())
on conflict (owner_account_id) do update set
  subscription_id = excluded.subscription_id,
  mailbox_seats = excluded.mailbox_seats,
  status = excluded.status,
  starts_at = excluded.starts_at,
  expires_at = excluded.expires_at,
  idempotency_key = excluded.idempotency_key,
  updated_at = now()
returning `+ownerPlanColumns,
		entitlement.OwnerAccountID,
		entitlement.SubscriptionID,
		entitlement.MailboxSeats,
		entitlement.Status,
		entitlement.StartsAt,
		entitlement.ExpiresAt,
		entitlement.IdempotencyKey,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "owner_plan_entitlements_idempotency_key_unique" {
			return service.OwnerPlanEntitlement{}, service.ErrOwnerPlanIdempotencyConflict
		}
		return service.OwnerPlanEntitlement{}, fmt.Errorf("upsert owner plan entitlement: %w", err)
	}
	return saved, nil
}

// GetAgentOwner resolves the internal owner account id of an owned Agent; an
// ownerless/standalone Agent returns an empty id.
func (s *PostgresStore) GetAgentOwner(ctx context.Context, agentID string) (string, error) {
	return resolveAgentOwner(ctx, s.pool, agentID)
}

// ResolveHumanAccountID resolves a public hum_... id to the internal
// public.accounts.account_id of a non-Agent account.
func (s *PostgresStore) ResolveHumanAccountID(ctx context.Context, publicID string) (string, bool, error) {
	var accountID string
	err := s.pool.QueryRow(ctx, `
select account_id
from accounts
where public_id = $1 and account_type <> 2
limit 1`, publicID).Scan(&accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("resolve human account id: %w", err)
	}
	return accountID, true, nil
}

func (s *PostgresStore) GetOwnerPlanEntitlement(ctx context.Context, ownerAccountID string) (service.OwnerPlanEntitlement, bool, error) {
	return queryOwnerPlanByOwner(ctx, s.pool, ownerAccountID)
}

func (s *PostgresStore) GetOwnerPlanEntitlementByIdempotencyKey(ctx context.Context, key string) (service.OwnerPlanEntitlement, bool, error) {
	return queryOwnerPlanByIdempotencyKey(ctx, s.pool, key)
}

func (s *PostgresStore) UpsertOwnerPlanEntitlement(ctx context.Context, entitlement service.OwnerPlanEntitlement) (service.OwnerPlanEntitlement, error) {
	return upsertOwnerPlanEntitlement(ctx, s.pool, entitlement)
}

// LoadOwnerQuotaState loads every persisted input needed for the owner-wide
// mailbox allocation and quota: the owner plan row, all owned Agent ids, all
// mailboxes across those Agents, their quota subjects and their grants.
func loadOwnerQuotaState(ctx context.Context, q querier, ownerAccountID string) (service.OwnerQuotaState, error) {
	state := service.OwnerQuotaState{
		OwnerAccountID: ownerAccountID,
		AgentIDs:       make([]string, 0),
		Mailboxes:      make([]service.Mailbox, 0),
		Subjects:       make(map[string]service.QuotaSubject),
		Grants:         make(map[string][]service.QuotaGrant),
	}

	agentRows, err := q.Query(ctx, `
select a.public_id
from accounts a
join agent_owners o on o.agent_account_id = a.account_id
where o.owner_account_id = $1 and a.account_type = 2
order by a.public_id asc`, ownerAccountID)
	if err != nil {
		return service.OwnerQuotaState{}, fmt.Errorf("query owned agent ids: %w", err)
	}
	for agentRows.Next() {
		var agentID string
		if err := agentRows.Scan(&agentID); err != nil {
			agentRows.Close()
			return service.OwnerQuotaState{}, fmt.Errorf("scan owned agent id: %w", err)
		}
		state.AgentIDs = append(state.AgentIDs, agentID)
	}
	if err := agentRows.Err(); err != nil {
		agentRows.Close()
		return service.OwnerQuotaState{}, fmt.Errorf("iterate owned agent ids: %w", err)
	}
	agentRows.Close()

	mailboxes, err := queryMailboxesByOwner(ctx, q, ownerAccountID)
	if err != nil {
		return service.OwnerQuotaState{}, err
	}
	state.Mailboxes = mailboxes

	subjectRows, err := q.Query(ctx, `
select agent_id, base_quantity, created_at, updated_at
from mail.quota_subjects
where agent_id = any($1::text[])`, state.AgentIDs)
	if err != nil {
		return service.OwnerQuotaState{}, fmt.Errorf("query owner quota subjects: %w", err)
	}
	for subjectRows.Next() {
		var subject service.QuotaSubject
		if err := subjectRows.Scan(&subject.AgentID, &subject.BaseQuantity, &subject.CreatedAt, &subject.UpdatedAt); err != nil {
			subjectRows.Close()
			return service.OwnerQuotaState{}, fmt.Errorf("scan owner quota subject: %w", err)
		}
		state.Subjects[subject.AgentID] = subject
	}
	if err := subjectRows.Err(); err != nil {
		subjectRows.Close()
		return service.OwnerQuotaState{}, fmt.Errorf("iterate owner quota subjects: %w", err)
	}
	subjectRows.Close()

	grantRows, err := q.Query(ctx, `
select `+grantColumns+`
from mail.quota_grants
where agent_id = any($1::text[])
order by agent_id asc, created_at asc, grant_id asc`, state.AgentIDs)
	if err != nil {
		return service.OwnerQuotaState{}, fmt.Errorf("query owner quota grants: %w", err)
	}
	for grantRows.Next() {
		grant, err := scanQuotaGrant(grantRows)
		if err != nil {
			grantRows.Close()
			return service.OwnerQuotaState{}, fmt.Errorf("scan owner quota grant: %w", err)
		}
		state.Grants[grant.AgentID] = append(state.Grants[grant.AgentID], grant)
	}
	if err := grantRows.Err(); err != nil {
		grantRows.Close()
		return service.OwnerQuotaState{}, fmt.Errorf("iterate owner quota grants: %w", err)
	}
	grantRows.Close()

	plan, found, err := queryOwnerPlanByOwner(ctx, q, ownerAccountID)
	if err != nil {
		return service.OwnerQuotaState{}, err
	}
	if found {
		state.Plan = plan
		state.HasPlan = true
	}
	return state, nil
}

func (s *PostgresStore) LoadOwnerQuotaState(ctx context.Context, ownerAccountID string) (service.OwnerQuotaState, error) {
	return loadOwnerQuotaState(ctx, s.pool, ownerAccountID)
}

// ListQuotaGrants returns all grants (active, expired and revoked) for an
// Agent in creation order.
func (s *PostgresStore) ListQuotaGrants(ctx context.Context, agentID string) ([]service.QuotaGrant, error) {
	return queryQuotaGrants(ctx, s.pool, agentID)
}

// GetQuotaGrantByIdempotencyKey resolves an idempotent grant retry or conflict.
func (s *PostgresStore) GetQuotaGrantByIdempotencyKey(ctx context.Context, key string) (service.QuotaGrant, bool, error) {
	grant, err := scanQuotaGrant(s.pool.QueryRow(ctx, `
select `+grantColumns+`
from mail.quota_grants
where idempotency_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.QuotaGrant{}, false, nil
	}
	if err != nil {
		return service.QuotaGrant{}, false, fmt.Errorf("query quota grant by idempotency key: %w", err)
	}
	return grant, true, nil
}

// GetQuotaGrantByOrderLine resolves a conflict on (source, order_id,
// order_line_id), the second unique key on quota_grants.
func (s *PostgresStore) GetQuotaGrantByOrderLine(ctx context.Context, source, orderID, orderLineID string) (service.QuotaGrant, bool, error) {
	grant, err := scanQuotaGrant(s.pool.QueryRow(ctx, `
select `+grantColumns+`
from mail.quota_grants
where source = $1 and order_id = $2 and order_line_id = $3`, source, orderID, orderLineID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.QuotaGrant{}, false, nil
	}
	if err != nil {
		return service.QuotaGrant{}, false, fmt.Errorf("query quota grant by order line: %w", err)
	}
	return grant, true, nil
}

// InsertQuotaGrant inserts a grant. inserted=false means one of the unique
// constraints (idempotency_key or source/order_id/order_line_id) rejected it;
// the service resolves that by reading the existing grant.
func (s *PostgresStore) InsertQuotaGrant(ctx context.Context, grant service.QuotaGrant) (service.QuotaGrant, bool, error) {
	created, err := scanQuotaGrant(s.pool.QueryRow(ctx, `
insert into mail.quota_grants (
  grant_id, agent_id, quantity, source, order_id, order_line_id,
  buyer_account_id, starts_at, expires_at, idempotency_key, reason
)
values (
  $1, $2, $3, $4, $5, $6,
  nullif($7, ''), $8, $9, $10, nullif($11, '')
)
on conflict do nothing
returning `+grantColumns,
		grant.GrantID,
		grant.AgentID,
		grant.Quantity,
		grant.Source,
		grant.OrderID,
		grant.OrderLineID,
		grant.BuyerAccountID,
		grant.StartsAt,
		grant.ExpiresAt,
		grant.IdempotencyKey,
		grant.Reason,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.QuotaGrant{}, false, nil
	}
	if err != nil {
		return service.QuotaGrant{}, false, fmt.Errorf("insert quota grant: %w", err)
	}
	return created, true, nil
}

// MessageSeqExists reports whether seq identifies a message in mailboxID. It is
// used to bind a cursor (seq:<mail_seq>) to the mailbox it was issued for; a
// cursor from another mailbox is rejected as invalid.
func (s *PostgresStore) MessageSeqExists(ctx context.Context, mailboxID uuid.UUID, seq int64) (bool, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
select exists (
  select 1 from mail.mail_messages
  where mailbox_id = $1 and mail_seq = $2
)`, mailboxID, seq).Scan(&exists); err != nil {
		return false, fmt.Errorf("check message cursor sequence: %w", err)
	}
	return exists, nil
}

// InsertInboundMessages stores the same raw MIME message once per mailbox in a
// single transaction. Each row gets its own id, mail_seq and read state.
func (s *PostgresStore) InsertInboundMessages(ctx context.Context, mailboxIDs []uuid.UUID, message service.InboundMessage) error {
	if len(mailboxIDs) == 0 {
		return nil
	}
	to := message.To
	if to == nil {
		to = []string{}
	}
	cc := message.Cc
	if cc == nil {
		cc = []string{}
	}
	headers := message.Headers
	if headers == nil {
		headers = map[string][]string{}
	}
	attachments := message.Attachments
	if attachments == nil {
		attachments = []service.Attachment{}
	}
	toJSON, err := json.Marshal(to)
	if err != nil {
		return fmt.Errorf("encode to addresses: %w", err)
	}
	ccJSON, err := json.Marshal(cc)
	if err != nil {
		return fmt.Errorf("encode cc addresses: %w", err)
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return fmt.Errorf("encode headers: %w", err)
	}
	attachmentsJSON, err := json.Marshal(attachments)
	if err != nil {
		return fmt.Errorf("encode attachments: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin inbound transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, mailboxID := range mailboxIDs {
		if _, err := tx.Exec(ctx, `
insert into mail.mail_messages (
  mailbox_id, direction, message_id_header, from_address, from_name,
  to_addresses, cc_addresses, subject, text_body, html_body, snippet,
  headers, attachments, raw_mime, raw_size_bytes
)
values (
  $1, 'inbound', nullif($2, ''), nullif($3, ''), nullif($4, ''),
  $5::jsonb, $6::jsonb, $7, $8, $9, $10,
  $11::jsonb, $12::jsonb, $13, $14
)`,
			mailboxID,
			message.MessageIDHeader,
			message.FromAddress,
			message.FromName,
			string(toJSON),
			string(ccJSON),
			message.Subject,
			message.TextBody,
			message.HTMLBody,
			message.Snippet,
			string(headersJSON),
			string(attachmentsJSON),
			message.Raw,
			len(message.Raw),
		); err != nil {
			return fmt.Errorf("insert inbound message: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit inbound transaction: %w", err)
	}
	return nil
}

// ListMessages returns at most limit newest-first rows and reports whether an
// older row exists. The caller resolves mailboxID from the authenticated Agent,
// so the WHERE clause cannot cross mailbox boundaries.
func (s *PostgresStore) ListMessages(ctx context.Context, mailboxID uuid.UUID, beforeSeq int64, limit int, unreadOnly bool) ([]service.InboxMessage, bool, error) {
	rows, err := s.pool.Query(ctx, `
select id, mail_seq,
       coalesce(from_address, ''), coalesce(from_name, ''),
       to_addresses, subject, snippet, received_at, read_at,
       jsonb_array_length(attachments) > 0
from mail.mail_messages
where mailbox_id = $1
  and ($2::bigint = 0 or mail_seq < $2::bigint)
  and ($3::boolean = false or read_at is null)
order by mail_seq desc
limit $4`, mailboxID, beforeSeq, unreadOnly, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("query inbox: %w", err)
	}
	defer rows.Close()

	items := make([]service.InboxMessage, 0, limit)
	for rows.Next() {
		var item service.InboxMessage
		var toJSON []byte
		if err := rows.Scan(
			&item.ID,
			&item.Seq,
			&item.FromAddress,
			&item.FromName,
			&toJSON,
			&item.Subject,
			&item.Snippet,
			&item.ReceivedAt,
			&item.ReadAt,
			&item.HasAttachments,
		); err != nil {
			return nil, false, fmt.Errorf("scan inbox row: %w", err)
		}
		if err := json.Unmarshal(toJSON, &item.To); err != nil {
			return nil, false, fmt.Errorf("decode inbox to addresses: %w", err)
		}
		if item.To == nil {
			item.To = []string{}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate inbox rows: %w", err)
	}
	if len(items) > limit {
		return items[:limit], true, nil
	}
	return items, false, nil
}

// MarkReadAndGet marks one message read and returns its full content. The
// mailbox_id predicate is the ownership check: an id from another mailbox is
// indistinguishable from an unknown id (found=false).
func (s *PostgresStore) MarkReadAndGet(ctx context.Context, mailboxID, messageID uuid.UUID) (service.Message, bool, error) {
	var message service.Message
	var toJSON, ccJSON, attachmentsJSON []byte
	err := s.pool.QueryRow(ctx, `
update mail.mail_messages
set read_at = coalesce(read_at, now())
where mailbox_id = $1 and id = $2
returning id, coalesce(from_address, ''), coalesce(from_name, ''),
          to_addresses, cc_addresses, subject, text_body, html_body,
          attachments, received_at, read_at`, mailboxID, messageID).Scan(
		&message.ID,
		&message.FromAddress,
		&message.FromName,
		&toJSON,
		&ccJSON,
		&message.Subject,
		&message.TextBody,
		&message.HTMLBody,
		&attachmentsJSON,
		&message.ReceivedAt,
		&message.ReadAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Message{}, false, nil
	}
	if err != nil {
		return service.Message{}, false, fmt.Errorf("mark message read: %w", err)
	}
	if err := json.Unmarshal(toJSON, &message.To); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message to addresses: %w", err)
	}
	if err := json.Unmarshal(ccJSON, &message.Cc); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message cc addresses: %w", err)
	}
	if err := json.Unmarshal(attachmentsJSON, &message.Attachments); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message attachments: %w", err)
	}
	if message.To == nil {
		message.To = []string{}
	}
	if message.Cc == nil {
		message.Cc = []string{}
	}
	if message.Attachments == nil {
		message.Attachments = []service.Attachment{}
	}
	return message, true, nil
}

// GetMessage reads one message without changing read_at. The mailbox_id
// predicate is the ownership/organization-visibility check: an id from another
// mailbox is indistinguishable from an unknown id (found=false).
func (s *PostgresStore) GetMessage(ctx context.Context, mailboxID, messageID uuid.UUID) (service.Message, bool, error) {
	var message service.Message
	var toJSON, ccJSON, attachmentsJSON []byte
	err := s.pool.QueryRow(ctx, `
select id, coalesce(from_address, ''), coalesce(from_name, ''),
       to_addresses, cc_addresses, subject, text_body, html_body,
       attachments, received_at, read_at
from mail.mail_messages
where mailbox_id = $1 and id = $2`, mailboxID, messageID).Scan(
		&message.ID,
		&message.FromAddress,
		&message.FromName,
		&toJSON,
		&ccJSON,
		&message.Subject,
		&message.TextBody,
		&message.HTMLBody,
		&attachmentsJSON,
		&message.ReceivedAt,
		&message.ReadAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Message{}, false, nil
	}
	if err != nil {
		return service.Message{}, false, fmt.Errorf("read message: %w", err)
	}
	if err := json.Unmarshal(toJSON, &message.To); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message to addresses: %w", err)
	}
	if err := json.Unmarshal(ccJSON, &message.Cc); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message cc addresses: %w", err)
	}
	if err := json.Unmarshal(attachmentsJSON, &message.Attachments); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message attachments: %w", err)
	}
	if message.To == nil {
		message.To = []string{}
	}
	if message.Cc == nil {
		message.Cc = []string{}
	}
	if message.Attachments == nil {
		message.Attachments = []service.Attachment{}
	}
	return message, true, nil
}
