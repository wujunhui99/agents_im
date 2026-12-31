// Package store is the PostgreSQL adapter for the subscription service. Every
// query uses fully-qualified subscription.* names and parameterized values, so
// the service never depends on search_path.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
)

const (
	maxPoolConns = 10
	minPoolConns = 2
)

// PostgresStore implements subscription.Store with pgx/v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

var _ subscription.Store = (*PostgresStore)(nil)

// NewPostgresStore opens a bounded connection pool and verifies connectivity.
// DSN parse errors are intentionally generic because pgx can echo a malformed
// DSN, which may contain a password.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("subscription: DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("subscription: DATABASE_URL is not a valid PostgreSQL DSN")
	}
	cfg.MaxConns = maxPoolConns
	cfg.MinConns = minPoolConns
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "subscription"
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("subscription: open postgres pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("subscription: ping postgres: %w", err)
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

// Ping checks database connectivity for /readyz.
func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("subscription: store is not configured")
	}
	return s.pool.Ping(ctx)
}

const subscriptionColumns = `id, owner_account_id, owner_email, plan, pending_plan, status,
	provider, provider_session_id, provider_subscription_id, provider_customer_id,
	provider_product_id, checkout_url, current_period_start, current_period_end,
	cancel_at_period_end, pending_downgrade_applied, revoked_at, last_event_at,
	last_event_id, version, created_at, updated_at`

func scanSubscription(row pgx.Row) (subscription.Subscription, error) {
	var sub subscription.Subscription
	var periodStart, periodEnd, revokedAt, lastEventAt pgtype.Timestamptz
	err := row.Scan(
		&sub.ID,
		&sub.OwnerAccountID,
		&sub.OwnerEmail,
		&sub.Plan,
		&sub.PendingPlan,
		&sub.Status,
		&sub.Provider,
		&sub.ProviderSessionID,
		&sub.ProviderSubscriptionID,
		&sub.ProviderCustomerID,
		&sub.ProviderProductID,
		&sub.CheckoutURL,
		&periodStart,
		&periodEnd,
		&sub.CancelAtPeriodEnd,
		&sub.PendingDowngradeApplied,
		&revokedAt,
		&lastEventAt,
		&sub.LastEventID,
		&sub.Version,
		&sub.CreatedAt,
		&sub.UpdatedAt,
	)
	if err != nil {
		return subscription.Subscription{}, err
	}
	sub.CurrentPeriodStart = timePointer(periodStart)
	sub.CurrentPeriodEnd = timePointer(periodEnd)
	sub.RevokedAt = timePointer(revokedAt)
	sub.LastEventAt = timePointer(lastEventAt)
	return sub, nil
}

func timePointer(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time.UTC()
	return &t
}

func timestamp(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: value.UTC(), Valid: true}
}

// CreatePendingSubscription expires prior pending checkouts for the owner and
// inserts a new pending subscription in one transaction. A unique violation on
// the live-subscription index maps to ErrLiveSubscriptionExists.
func (s *PostgresStore) CreatePendingSubscription(ctx context.Context, sub subscription.Subscription) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin create pending subscription: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `
update subscription.subscriptions
set status = 'expired', cancel_at_period_end = false, checkout_url = '', updated_at = $2
where owner_account_id = $1 and status = 'pending'`, sub.OwnerAccountID, sub.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("expire pending subscriptions: %w", err)
	}
	_, err = tx.Exec(ctx, `
insert into subscription.subscriptions (
  id, owner_account_id, owner_email, plan, status, provider, provider_product_id,
  created_at, updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		sub.ID,
		sub.OwnerAccountID,
		sub.OwnerEmail,
		sub.Plan,
		sub.Status,
		sub.Provider,
		sub.ProviderProductID,
		sub.CreatedAt.UTC(),
		sub.UpdatedAt.UTC(),
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "subscriptions_one_live_per_owner") {
			return subscription.ErrLiveSubscriptionExists
		}
		return fmt.Errorf("insert subscription: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit create pending subscription: %w", err)
	}
	return nil
}

// DeletePendingSubscription removes an unlinked pending checkout row.
func (s *PostgresStore) DeletePendingSubscription(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
delete from subscription.subscriptions where id = $1 and status = 'pending'`, id)
	if err != nil {
		return fmt.Errorf("delete pending subscription: %w", err)
	}
	return nil
}

// UpdatePendingCheckout records the Creem hosted checkout session/url.
func (s *PostgresStore) UpdatePendingCheckout(ctx context.Context, id, sessionID, checkoutURL string, expiresAt *time.Time, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
update subscription.subscriptions
set provider_session_id = $2,
    checkout_url = $3,
    checkout_expires_at = $4,
    updated_at = $5
where id = $1 and status = 'pending'`,
		id, sessionID, checkoutURL, timestamp(expiresAt), now.UTC())
	if err != nil {
		return fmt.Errorf("update pending checkout: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("pending subscription not found")
	}
	return nil
}

// GetSubscription loads one subscription by internal id.
func (s *PostgresStore) GetSubscription(ctx context.Context, id string) (subscription.Subscription, bool, error) {
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return subscription.Subscription{}, false, nil
	}
	if err != nil {
		return subscription.Subscription{}, false, fmt.Errorf("select subscription: %w", err)
	}
	return sub, true, nil
}

// GetByProviderSubscriptionID loads one subscription by Creem subscription id.
func (s *PostgresStore) GetByProviderSubscriptionID(ctx context.Context, providerSubID string) (subscription.Subscription, bool, error) {
	if providerSubID == "" {
		return subscription.Subscription{}, false, nil
	}
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where provider_subscription_id = $1`, providerSubID))
	if errors.Is(err, pgx.ErrNoRows) {
		return subscription.Subscription{}, false, nil
	}
	if err != nil {
		return subscription.Subscription{}, false, fmt.Errorf("select subscription by provider id: %w", err)
	}
	return sub, true, nil
}

// GetLatestByOwner loads the owner's most recent subscription row.
func (s *PostgresStore) GetLatestByOwner(ctx context.Context, ownerAccountID string) (subscription.Subscription, bool, error) {
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where owner_account_id = $1
order by created_at desc, id desc
limit 1`, ownerAccountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return subscription.Subscription{}, false, nil
	}
	if err != nil {
		return subscription.Subscription{}, false, fmt.Errorf("select latest subscription: %w", err)
	}
	return sub, true, nil
}

// GetLiveByOwner loads the owner's single live subscription, if any.
func (s *PostgresStore) GetLiveByOwner(ctx context.Context, ownerAccountID string) (subscription.Subscription, bool, error) {
	sub, err := scanSubscription(s.pool.QueryRow(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where owner_account_id = $1
  and status in ('active', 'scheduled_cancel', 'past_due', 'unpaid', 'paused')
order by created_at desc, id desc
limit 1`, ownerAccountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return subscription.Subscription{}, false, nil
	}
	if err != nil {
		return subscription.Subscription{}, false, fmt.Errorf("select live subscription: %w", err)
	}
	return sub, true, nil
}

// ClaimEvent inserts or re-claims a webhook event for processing.
func (s *PostgresStore) ClaimEvent(ctx context.Context, event subscription.Event) (subscription.EventState, error) {
	var state subscription.EventState
	payload := strings.TrimSpace(string(event.Payload))
	if payload == "" {
		payload = "null"
	}
	err := s.pool.QueryRow(ctx, `
insert into subscription.events (
  event_id, event_type, subscription_id, provider_subscription_id, owner_account_id,
  event_created_at, status, attempts, payload, created_at
) values ($1,$2,$3,$4,$5,$6,'processing',1,$7,now())
on conflict (event_id) do update
set attempts = case when subscription.events.status = 'processed' then subscription.events.attempts else subscription.events.attempts + 1 end,
    status = case when subscription.events.status = 'processed' then 'processed' else 'processing' end,
    last_error = case when subscription.events.status = 'processed' then subscription.events.last_error else '' end
returning status, attempts`,
		event.ID,
		event.Type,
		event.SubscriptionID,
		event.ProviderSubscriptionID,
		event.OwnerAccountID,
		event.CreatedAt.UTC(),
		payload,
	).Scan(&state.Status, &state.Attempts)
	if err != nil {
		return subscription.EventState{}, fmt.Errorf("claim event: %w", err)
	}
	return state, nil
}

// MarkEventProcessed marks an event processed after state and sync succeed.
func (s *PostgresStore) MarkEventProcessed(ctx context.Context, eventID string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
update subscription.events
set status = 'processed', processed_at = $2, last_error = ''
where event_id = $1`, eventID, now.UTC())
	if err != nil {
		return fmt.Errorf("mark event processed: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("event not found for processed update")
	}
	return nil
}

// MarkEventFailed records a retryable failure without touching processed events.
func (s *PostgresStore) MarkEventFailed(ctx context.Context, eventID, reason string) error {
	_, err := s.pool.Exec(ctx, `
update subscription.events
set status = 'failed', last_error = $2
where event_id = $1 and status <> 'processed'`, eventID, truncate(reason, 200))
	if err != nil {
		return fmt.Errorf("mark event failed: %w", err)
	}
	return nil
}

// ApplyState updates the subscription with optimistic concurrency and
// consolidates desired entitlement sync rows in one transaction. It returns the
// desired sync rows that still need a push (pending).
func (s *PostgresStore) ApplyState(ctx context.Context, sub subscription.Subscription, expectedVersion int64, syncs []subscription.SyncDesired) ([]subscription.GrantSync, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin apply state: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
update subscription.subscriptions
set plan = $2,
    pending_plan = $3,
    status = $4,
    provider_subscription_id = $5,
    provider_customer_id = $6,
    provider_product_id = $7,
    checkout_url = $8,
    current_period_start = $9,
    current_period_end = $10,
    cancel_at_period_end = $11,
    pending_downgrade_applied = $12,
    revoked_at = $13,
    last_event_at = $14,
    last_event_id = $15,
    version = version + 1,
    updated_at = $16
where id = $1 and version = $17`,
		sub.ID,
		sub.Plan,
		sub.PendingPlan,
		sub.Status,
		sub.ProviderSubscriptionID,
		sub.ProviderCustomerID,
		sub.ProviderProductID,
		sub.CheckoutURL,
		timestamp(sub.CurrentPeriodStart),
		timestamp(sub.CurrentPeriodEnd),
		sub.CancelAtPeriodEnd,
		sub.PendingDowngradeApplied,
		timestamp(sub.RevokedAt),
		timestamp(sub.LastEventAt),
		sub.LastEventID,
		sub.UpdatedAt.UTC(),
		expectedVersion,
	)
	if err != nil {
		return nil, fmt.Errorf("update subscription state: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return nil, subscription.ErrVersionConflict
	}
	pending := make([]subscription.GrantSync, 0, len(syncs))
	for _, desired := range syncs {
		_, err := tx.Exec(ctx, `
update subscription.grant_sync
set sync_status = 'superseded', updated_at = $4
where subscription_id = $1 and target = $2 and idempotency_key <> $3 and sync_status = 'pending'`,
			desired.SubscriptionID, desired.Target, desired.IdempotencyKey, sub.UpdatedAt.UTC())
		if err != nil {
			return nil, fmt.Errorf("supersede grant sync: %w", err)
		}
		var (
			id         int64
			syncStatus string
			attempts   int
			lastError  string
		)
		err = tx.QueryRow(ctx, `
insert into subscription.grant_sync as gs (
  subscription_id, target, owner_account_id, plan, seats, status,
  starts_at, expires_at, idempotency_key, sync_status, attempts, last_error, created_at, updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',0,'',$10,$10)
on conflict (idempotency_key) do update
set sync_status = case when gs.sync_status = 'superseded' then 'pending' else gs.sync_status end,
    last_error = case when gs.sync_status = 'superseded' then '' else gs.last_error end,
    updated_at = $10
returning id, sync_status, attempts, last_error`,
			desired.SubscriptionID,
			desired.Target,
			desired.OwnerAccountID,
			desired.Plan,
			desired.Seats,
			desired.Status,
			desired.StartsAt.UTC(),
			desired.ExpiresAt.UTC(),
			desired.IdempotencyKey,
			sub.UpdatedAt.UTC(),
		).Scan(&id, &syncStatus, &attempts, &lastError)
		if err != nil {
			return nil, fmt.Errorf("upsert grant sync: %w", err)
		}
		if syncStatus == subscription.SyncPending {
			pending = append(pending, subscription.GrantSync{
				ID:          id,
				SyncDesired: desired,
				SyncStatus:  syncStatus,
				Attempts:    attempts,
				LastError:   lastError,
			})
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit apply state: %w", err)
	}
	return pending, nil
}

const grantSyncColumns = `id, target, subscription_id, owner_account_id, plan, seats, status,
	starts_at, expires_at, idempotency_key, sync_status, attempts, last_error`

func scanGrantSync(row pgx.Row) (subscription.GrantSync, error) {
	var item subscription.GrantSync
	err := row.Scan(
		&item.ID,
		&item.Target,
		&item.SubscriptionID,
		&item.OwnerAccountID,
		&item.Plan,
		&item.Seats,
		&item.Status,
		&item.StartsAt,
		&item.ExpiresAt,
		&item.IdempotencyKey,
		&item.SyncStatus,
		&item.Attempts,
		&item.LastError,
	)
	if err != nil {
		return subscription.GrantSync{}, err
	}
	return item, nil
}

// MarkSyncSynced marks a grant sync row pushed successfully.
func (s *PostgresStore) MarkSyncSynced(ctx context.Context, idempotencyKey string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
update subscription.grant_sync
set sync_status = 'synced', last_error = '', synced_at = $2, updated_at = $2
where idempotency_key = $1`, idempotencyKey, now.UTC())
	if err != nil {
		return fmt.Errorf("mark sync synced: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("grant sync row not found")
	}
	return nil
}

// RecordSyncFailure increments attempts and records a bounded failure reason;
// the row stays pending for reaper/redelivery retry.
func (s *PostgresStore) RecordSyncFailure(ctx context.Context, idempotencyKey, reason string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
update subscription.grant_sync
set attempts = attempts + 1,
    last_error = $2,
    updated_at = $3
where idempotency_key = $1 and sync_status = 'pending'`, idempotencyKey, truncate(reason, 200), now.UTC())
	if err != nil {
		return fmt.Errorf("record sync failure: %w", err)
	}
	return nil
}

// ListPendingSync returns pending entitlement pushes across subscriptions.
func (s *PostgresStore) ListPendingSync(ctx context.Context, limit int) ([]subscription.GrantSync, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
select `+grantSyncColumns+`
from subscription.grant_sync
where sync_status = 'pending'
order by id
limit $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending sync: %w", err)
	}
	defer rows.Close()
	return collectGrantSyncs(rows)
}

// ListPendingSyncForSubscription returns pending pushes for one subscription.
func (s *PostgresStore) ListPendingSyncForSubscription(ctx context.Context, subscriptionID string) ([]subscription.GrantSync, error) {
	rows, err := s.pool.Query(ctx, `
select `+grantSyncColumns+`
from subscription.grant_sync
where subscription_id = $1 and sync_status = 'pending'
order by id`, subscriptionID)
	if err != nil {
		return nil, fmt.Errorf("list pending sync for subscription: %w", err)
	}
	defer rows.Close()
	return collectGrantSyncs(rows)
}

func collectGrantSyncs(rows pgx.Rows) ([]subscription.GrantSync, error) {
	items := make([]subscription.GrantSync, 0)
	for rows.Next() {
		item, err := scanGrantSync(rows)
		if err != nil {
			return nil, fmt.Errorf("scan grant sync: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate grant sync: %w", err)
	}
	return items, nil
}

// ListExpiryCandidates returns live subscriptions whose period end has passed.
func (s *PostgresStore) ListExpiryCandidates(ctx context.Context, now time.Time) ([]subscription.Subscription, error) {
	rows, err := s.pool.Query(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where status in ('active', 'scheduled_cancel', 'past_due', 'unpaid', 'paused')
  and current_period_end is not null
  and current_period_end <= $1
order by current_period_end, id`, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("list expiry candidates: %w", err)
	}
	defer rows.Close()
	return collectSubscriptions(rows)
}

// ListStalePending returns pending checkouts older than cutoff.
func (s *PostgresStore) ListStalePending(ctx context.Context, cutoff time.Time) ([]subscription.Subscription, error) {
	rows, err := s.pool.Query(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where status = 'pending' and created_at <= $1
order by created_at, id`, cutoff.UTC())
	if err != nil {
		return nil, fmt.Errorf("list stale pending: %w", err)
	}
	defer rows.Close()
	return collectSubscriptions(rows)
}

// ListDowngradeCandidates returns live (active, past_due, unpaid, paused) subscriptions whose pending downgrade
// is due within one hour before period end and has not been applied yet.
func (s *PostgresStore) ListDowngradeCandidates(ctx context.Context, now time.Time) ([]subscription.Subscription, error) {
	rows, err := s.pool.Query(ctx, `
select `+subscriptionColumns+`
from subscription.subscriptions
where status in ('active', 'past_due', 'unpaid', 'paused')
  and pending_plan <> ''
  and pending_downgrade_applied = false
  and cancel_at_period_end = false
  and current_period_end is not null
  and current_period_end - interval '1 hour' <= $1
  and current_period_end > $1
order by current_period_end, id`, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("list downgrade candidates: %w", err)
	}
	defer rows.Close()
	return collectSubscriptions(rows)
}

func collectSubscriptions(rows pgx.Rows) ([]subscription.Subscription, error) {
	items := make([]subscription.Subscription, 0)
	for rows.Next() {
		item, err := scanSubscription(rows)
		if err != nil {
			return nil, fmt.Errorf("scan subscription: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate subscriptions: %w", err)
	}
	return items, nil
}

func truncate(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) > max {
		return value[:max]
	}
	return value
}
