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

const mailboxColumns = `id, owner_account_id, address, prefix, domain, is_primary, is_free, coalesce(org_id, ''), created_at`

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
		&mailbox.OwnerAccountID,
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

func queryMailboxesByOwner(ctx context.Context, q querier, ownerAccountID string) ([]service.Mailbox, error) {
	rows, err := q.Query(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where owner_account_id = $1
order by is_primary desc, created_at asc, id asc`, ownerAccountID)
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

func queryMailboxByOwnerAndAddress(ctx context.Context, q querier, ownerAccountID, address string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(q.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where owner_account_id = $1 and address = $2`, ownerAccountID, address))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by owner and address: %w", err)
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
insert into mail.mailboxes (owner_account_id, address, prefix, domain, is_primary, is_free)
values ($1, $2, $3, $4, $5, $6)
on conflict do nothing
returning `+mailboxColumns, mailbox.OwnerAccountID, mailbox.Address, mailbox.Prefix, mailbox.Domain, mailbox.IsPrimary, mailbox.IsFree))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("insert mailbox: %w", err)
	}
	return created, true, nil
}

// ResolveMailOwner resolves a public token/tool subject, internal account id,
// or durable legacy alias to the canonical mailbox owner account id.
func (s *PostgresStore) ResolveMailOwner(ctx context.Context, subjectID string) (service.MailOwner, error) {
	subjectID = strings.TrimSpace(subjectID)
	if subjectID == "" {
		return service.MailOwner{}, errors.New("mailbox owner subject is required")
	}
	if strings.HasPrefix(subjectID, "hum_") {
		var accountID string
		err := s.pool.QueryRow(ctx, `
select account_id from accounts where public_id = $1 and account_type <> 2`, subjectID).Scan(&accountID)
		if err == nil {
			return service.MailOwner{AccountID: accountID, IsHuman: true}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return service.MailOwner{}, fmt.Errorf("resolve human owner: %w", err)
		}
	}
	if strings.HasPrefix(subjectID, "agt_") {
		var accountID string
		var accountType int
		err := s.pool.QueryRow(ctx, `
select account_id, account_type from accounts where public_id = $1`, subjectID).Scan(&accountID, &accountType)
		if err == nil && accountType == 2 {
			var humanID string
			ownerErr := s.pool.QueryRow(ctx, `
select h.account_id
from agent_owners o
join accounts h on h.account_id = o.owner_account_id and h.account_type <> 2
where o.agent_account_id = $1`, accountID).Scan(&humanID)
			if ownerErr == nil {
				return service.MailOwner{AccountID: humanID, IsHuman: true}, nil
			}
			if !errors.Is(ownerErr, pgx.ErrNoRows) {
				return service.MailOwner{}, fmt.Errorf("resolve agent human owner: %w", ownerErr)
			}
			return service.MailOwner{AccountID: accountID, IsHuman: false}, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return service.MailOwner{}, fmt.Errorf("resolve agent account: %w", err)
		}
	}
	// Internal account id (numeric) or legacy alias.
	var accountID string
	var accountType int
	err := s.pool.QueryRow(ctx, `
select account_id, account_type from accounts where account_id::text = $1`, subjectID).Scan(&accountID, &accountType)
	if err == nil {
		return service.MailOwner{AccountID: accountID, IsHuman: accountType != 2}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return service.MailOwner{}, fmt.Errorf("resolve owner account: %w", err)
	}
	var aliasOwner string
	err = s.pool.QueryRow(ctx, `
select owner_account_id from mail.owner_aliases where subject_id = $1`, subjectID).Scan(&aliasOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		if ValidOwnerSubjectShapes(subjectID) {
			return service.MailOwner{AccountID: subjectID, IsHuman: strings.HasPrefix(subjectID, "hum_")}, nil
		}
		return service.MailOwner{}, fmt.Errorf("mailbox owner %q was not found", subjectID)
	}
	if err != nil {
		return service.MailOwner{}, fmt.Errorf("resolve owner alias: %w", err)
	}
	err = s.pool.QueryRow(ctx, `
select account_id, account_type from accounts where account_id::text = $1`, aliasOwner).Scan(&accountID, &accountType)
	if err == nil {
		return service.MailOwner{AccountID: accountID, IsHuman: accountType != 2}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return service.MailOwner{}, fmt.Errorf("resolve alias target account: %w", err)
	}
	return service.MailOwner{AccountID: aliasOwner, IsHuman: strings.HasPrefix(aliasOwner, "hum_")}, nil
}

// ValidOwnerSubjectShapes is the non-account fallback shape check for legacy
// subjects that have no identity row but are still valid opaque owner keys.
func ValidOwnerSubjectShapes(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !(ch >= 'a' && ch <= 'z') && !(ch >= 'A' && ch <= 'Z') && !(ch >= '0' && ch <= '9') && ch != '_' && ch != '-' {
			return false
		}
	}
	return true
}

// GetMailboxByOwner returns the owner's primary mailbox.
func (s *PostgresStore) GetMailboxByOwner(ctx context.Context, ownerAccountID string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where owner_account_id = $1 and is_primary`, ownerAccountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query primary mailbox by owner: %w", err)
	}
	return mailbox, true, nil
}

// ListMailboxesByOwner returns all of the owner's mailboxes in retention
// order: primary first, then created_at, id ascending.
func (s *PostgresStore) ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]service.Mailbox, error) {
	return queryMailboxesByOwner(ctx, s.pool, ownerAccountID)
}

// GetMailboxByOwnerAndID returns one mailbox only when it belongs to the owner.
func (s *PostgresStore) GetMailboxByOwnerAndID(ctx context.Context, ownerAccountID string, mailboxID uuid.UUID) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where owner_account_id = $1 and id = $2`, ownerAccountID, mailboxID))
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
// owning organization of one mailbox owned by ownerAccountID. found=false covers
// both an unknown id and a mailbox owned by another account.
func (s *PostgresStore) SetMailboxOrganization(ctx context.Context, ownerAccountID string, mailboxID uuid.UUID, orgID string) (service.Mailbox, bool, error) {
	updated, err := scanMailbox(s.pool.QueryRow(ctx, `
update mail.mailboxes
set org_id = nullif($3, '')
where owner_account_id = $1 and id = $2
returning `+mailboxColumns, ownerAccountID, mailboxID, orgID))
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

func (q *quotaTx) ListMailboxesByOwner(ctx context.Context, ownerAccountID string) ([]service.Mailbox, error) {
	return queryMailboxesByOwner(ctx, q.tx, ownerAccountID)
}

func (q *quotaTx) GetMailboxByOwnerAndAddress(ctx context.Context, ownerAccountID, address string) (service.Mailbox, bool, error) {
	return queryMailboxByOwnerAndAddress(ctx, q.tx, ownerAccountID, address)
}

func (q *quotaTx) GetMailboxByAddress(ctx context.Context, address string) (service.Mailbox, bool, error) {
	return queryMailboxByAddress(ctx, q.tx, address)
}

func (q *quotaTx) ListQuotaGrants(ctx context.Context, ownerAccountID string) ([]service.QuotaGrant, error) {
	return queryQuotaGrants(ctx, q.tx, ownerAccountID)
}

func (q *quotaTx) InsertMailbox(ctx context.Context, mailbox service.Mailbox) (service.Mailbox, bool, error) {
	return insertMailbox(ctx, q.tx, mailbox)
}

func (q *quotaTx) GetEffectivePlanSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error) {
	return getEffectivePlanSeats(ctx, q.tx, ownerAccountID, now)
}

// ClaimMailbox runs fn in one transaction after taking a transaction-scoped
// advisory lock for the owner, lazily creating the owner's quota_subjects row
// with defaultBaseQuantity when absent and locking it FOR UPDATE. Any fn error
// rolls everything back. The address unique constraint remains the final
// arbiter across unrelated owners.
func (s *PostgresStore) ClaimMailbox(ctx context.Context, ownerAccountID string, defaultBaseQuantity int, fn func(ctx context.Context, tx service.QuotaTx, subject service.QuotaSubject) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin claim transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Per-owner serialization point. The key is namespace-prefixed and hashed to
	// bigint; collisions only add harmless extra serialization.
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "mailbox:owner_free_pool:"+ownerAccountID); err != nil {
		return fmt.Errorf("lock owner free pool: %w", err)
	}
	if _, err := tx.Exec(ctx, `
insert into mail.quota_subjects (owner_account_id, base_quantity)
values ($1, $2)
on conflict (owner_account_id) do nothing`, ownerAccountID, defaultBaseQuantity); err != nil {
		return fmt.Errorf("ensure quota subject: %w", err)
	}
	subject, err := scanQuotaSubject(tx.QueryRow(ctx, `
select owner_account_id, base_quantity, created_at, updated_at
from mail.quota_subjects
where owner_account_id = $1
for update`, ownerAccountID))
	if err != nil {
		return fmt.Errorf("lock quota subject: %w", err)
	}
	if err := fn(ctx, &quotaTx{tx: tx}, subject); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit claim transaction: %w", err)
	}
	return nil
}

// GetQuotaSubject reads the persisted free-capacity row without creating it.
func (s *PostgresStore) GetQuotaSubject(ctx context.Context, ownerAccountID string) (service.QuotaSubject, bool, error) {
	subject, err := scanQuotaSubject(s.pool.QueryRow(ctx, `
select owner_account_id, base_quantity, created_at, updated_at
from mail.quota_subjects
where owner_account_id = $1`, ownerAccountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.QuotaSubject{}, false, nil
	}
	if err != nil {
		return service.QuotaSubject{}, false, fmt.Errorf("query quota subject: %w", err)
	}
	return subject, true, nil
}

// EnsureQuotaSubject lazily creates the owner's row with the default base
// quantity when it does not exist yet and returns the persisted row. An existing
// row keeps its stored base_quantity (grandfathered).
func (s *PostgresStore) EnsureQuotaSubject(ctx context.Context, ownerAccountID string, defaultBaseQuantity int) (service.QuotaSubject, error) {
	if _, err := s.pool.Exec(ctx, `
insert into mail.quota_subjects (owner_account_id, base_quantity)
values ($1, $2)
on conflict (owner_account_id) do nothing`, ownerAccountID, defaultBaseQuantity); err != nil {
		return service.QuotaSubject{}, fmt.Errorf("ensure quota subject: %w", err)
	}
	subject, found, err := s.GetQuotaSubject(ctx, ownerAccountID)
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
	err := row.Scan(&subject.OwnerAccountID, &subject.BaseQuantity, &subject.CreatedAt, &subject.UpdatedAt)
	return subject, err
}

const grantColumns = `grant_id, owner_account_id, quantity, source, order_id, order_line_id,
buyer_account_id, starts_at, expires_at, revoked_at, reason, idempotency_key, created_at`

func scanQuotaGrant(row pgx.Row) (service.QuotaGrant, error) {
	var grant service.QuotaGrant
	var buyerAccountID, reason *string
	err := row.Scan(
		&grant.GrantID,
		&grant.OwnerAccountID,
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

func queryQuotaGrants(ctx context.Context, q querier, ownerAccountID string) ([]service.QuotaGrant, error) {
	rows, err := q.Query(ctx, `
select `+grantColumns+`
from mail.quota_grants
where owner_account_id = $1
order by created_at asc, grant_id asc`, ownerAccountID)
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

func getEffectivePlanSeats(ctx context.Context, q querier, ownerAccountID string, now time.Time) (int, error) {
	var seats int
	if err := q.QueryRow(ctx, `
select coalesce((
  select mailbox_seats from mail.owner_plan_entitlements
  where owner_account_id = $1 and status = 'active'
    and starts_at <= $2 and expires_at > $2
), 0)`, ownerAccountID, now).Scan(&seats); err != nil {
		return 0, fmt.Errorf("query effective owner plan seats: %w", err)
	}
	return seats, nil
}

// GetEffectivePlanSeats returns the owner plan seats contributing capacity at now.
func (s *PostgresStore) GetEffectivePlanSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error) {
	return getEffectivePlanSeats(ctx, s.pool, ownerAccountID, now)
}

// ListQuotaGrants returns all grants (active, expired and revoked) for an owner
// in creation order.
func (s *PostgresStore) ListQuotaGrants(ctx context.Context, ownerAccountID string) ([]service.QuotaGrant, error) {
	return queryQuotaGrants(ctx, s.pool, ownerAccountID)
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
  grant_id, owner_account_id, quantity, source, order_id, order_line_id,
  buyer_account_id, starts_at, expires_at, idempotency_key, reason
)
values (
  $1, $2, $3, $4, $5, $6,
  nullif($7, ''), $8, $9, $10, nullif($11, '')
)
on conflict do nothing
returning `+grantColumns,
		grant.GrantID,
		grant.OwnerAccountID,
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
