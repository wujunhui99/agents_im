// Package store is the PostgreSQL adapter for mailpay. Every query uses
// fully-qualified mailpay.* names and parameterized values, so the service never
// depends on search_path.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
)

const (
	maxPoolConns = 10
	minPoolConns = 2
)

// PostgresStore implements payment.Store with pgx/v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

var _ payment.Store = (*PostgresStore)(nil)

// NewPostgresStore opens a bounded connection pool and verifies connectivity.
// DSN parse errors are intentionally generic because pgx can echo a malformed
// DSN, which may contain a password.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("mailpay: DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("mailpay: DATABASE_URL is not a valid PostgreSQL DSN")
	}
	cfg.MaxConns = maxPoolConns
	cfg.MinConns = minPoolConns
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "mailpay"
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("mailpay: open postgres pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("mailpay: ping postgres: %w", err)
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
		return errors.New("mailpay: store is not configured")
	}
	return s.pool.Ping(ctx)
}

const orderColumns = `id, buyer_account_id, buyer_email, owner_account_id, agent_id, quantity,
	unit_price_cents, amount_cents, trim(currency) AS currency, term_months, provider,
	provider_session_id, checkout_url, expires_at, status, provider_order_id,
	provider_payment_id, grant_idempotency_key, failure_reason, created_at, updated_at, paid_at, granted_at`

func scanOrder(row pgx.Row) (payment.Order, error) {
	var order payment.Order
	var expiresAt, paidAt, grantedAt pgtype.Timestamptz
	err := row.Scan(
		&order.ID,
		&order.BuyerAccountID,
		&order.BuyerEmail,
		&order.OwnerAccountID,
		&order.AgentID,
		&order.Quantity,
		&order.UnitPriceCents,
		&order.AmountCents,
		&order.Currency,
		&order.TermMonths,
		&order.Provider,
		&order.ProviderSessionID,
		&order.CheckoutURL,
		&expiresAt,
		&order.Status,
		&order.ProviderOrderID,
		&order.ProviderPaymentID,
		&order.GrantIdempotencyKey,
		&order.FailureReason,
		&order.CreatedAt,
		&order.UpdatedAt,
		&paidAt,
		&grantedAt,
	)
	if err != nil {
		return payment.Order{}, err
	}
	order.ExpiresAt = timePointer(expiresAt)
	order.PaidAt = timePointer(paidAt)
	order.GrantedAt = timePointer(grantedAt)
	return order, nil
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

// CreateOrder inserts a new pending order with server-computed pricing.
func (s *PostgresStore) CreateOrder(ctx context.Context, order payment.Order) error {
	_, err := s.pool.Exec(ctx, `
insert into mailpay.orders (
  id, buyer_account_id, buyer_email, owner_account_id, agent_id, quantity, unit_price_cents,
  amount_cents, currency, term_months, provider, status, created_at, updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		order.ID,
		order.BuyerAccountID,
		order.BuyerEmail,
		order.OwnerAccountID,
		order.AgentID,
		order.Quantity,
		order.UnitPriceCents,
		order.AmountCents,
		order.Currency,
		order.TermMonths,
		order.Provider,
		order.Status,
		order.CreatedAt.UTC(),
		order.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("insert order: %w", err)
	}
	return nil
}

// GetOrder loads one order. A missing order is (Order{}, false, nil).
func (s *PostgresStore) GetOrder(ctx context.Context, id string) (payment.Order, bool, error) {
	order, err := scanOrder(s.pool.QueryRow(ctx, `
select `+orderColumns+`
from mailpay.orders
where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return payment.Order{}, false, nil
	}
	if err != nil {
		return payment.Order{}, false, fmt.Errorf("select order: %w", err)
	}
	return order, true, nil
}

// UpdateOrderCheckout records the provider session, checkout URL and expiry.
// Only pending orders may be updated; losing this race is an error.
func (s *PostgresStore) UpdateOrderCheckout(ctx context.Context, id, sessionID, checkoutURL string, expiresAt *time.Time, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
update mailpay.orders
set provider_session_id = $2,
    checkout_url = $3,
    expires_at = $4,
    updated_at = $5
where id = $1 and status = 'pending'`,
		id, sessionID, checkoutURL, timestamp(expiresAt), now.UTC())
	if err != nil {
		return fmt.Errorf("update order checkout: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("order is no longer pending")
	}
	return nil
}

// MarkOrderFailed marks a still-pending order failed with a bounded reason. A
// late webhook that already moved the order to paid is never overwritten.
func (s *PostgresStore) MarkOrderFailed(ctx context.Context, id, reason string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
update mailpay.orders
set status = 'failed',
    failure_reason = $2,
    updated_at = $3
where id = $1 and status = 'pending'`, id, reason, now.UTC())
	if err != nil {
		return fmt.Errorf("mark order failed: %w", err)
	}
	return nil
}

// ClaimEvent inserts or re-claims an event for processing. Processed events
// stay processed and are not counted as new attempts; failed/processing events
// become processing again with an incremented attempt count.
func (s *PostgresStore) ClaimEvent(ctx context.Context, event payment.Event) (payment.EventState, error) {
	var state payment.EventState
	err := s.pool.QueryRow(ctx, `
insert into mailpay.events (
  dedupe_key, provider, event_type, event_id, order_id, status, attempts, payload, created_at
) values ($1,$2,$3,$4,$5,'processing',1,$6,now())
on conflict (dedupe_key) do update
set attempts = case when mailpay.events.status = 'processed' then mailpay.events.attempts else mailpay.events.attempts + 1 end,
    status = case when mailpay.events.status = 'processed' then 'processed' else 'processing' end,
    last_error = case when mailpay.events.status = 'processed' then mailpay.events.last_error else '' end
returning status, attempts`,
		event.DedupeKey,
		event.Provider,
		event.EventType,
		event.EventID,
		event.OrderID,
		string(event.Payload),
	).Scan(&state.Status, &state.Attempts)
	if err != nil {
		return payment.EventState{}, fmt.Errorf("claim event: %w", err)
	}
	return state, nil
}

// RecordProviderPayment moves pending/failed/expired orders to paid at most
// once, keeps the first paid_at, fills provider identifiers if absent, and
// stores the mailbox grant idempotency key of the first verified completed event.
// Later events/retries for the same order reuse that key, so a second distinct
// event id cannot grant the order twice. It is a no-op for granted/refunded
// orders (the caller reloads to decide).
func (s *PostgresStore) RecordProviderPayment(ctx context.Context, id, providerOrderID, providerPaymentID, grantIdempotencyKey string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
update mailpay.orders
set status = case when status in ('pending','failed','expired') then 'paid' else status end,
    paid_at = case when status in ('pending','failed','expired') and paid_at is null then $4 else paid_at end,
    provider_order_id = case when provider_order_id = '' then $2 else provider_order_id end,
    provider_payment_id = case when provider_payment_id = '' then $3 else provider_payment_id end,
    grant_idempotency_key = case when grant_idempotency_key = '' then $5 else grant_idempotency_key end,
    failure_reason = case when status in ('pending','failed','expired') then '' else failure_reason end,
    updated_at = $4
where id = $1 and status in ('pending','failed','expired','paid')`,
		id, providerOrderID, providerPaymentID, now.UTC(), grantIdempotencyKey)
	if err != nil {
		return fmt.Errorf("record provider payment: %w", err)
	}
	return nil
}

// MarkOrderGranted transitions paid -> granted and preserves the first
// granted_at. A no-op for any other state (the caller reloads to verify).
func (s *PostgresStore) MarkOrderGranted(ctx context.Context, id string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
update mailpay.orders
set status = 'granted',
    granted_at = coalesce(granted_at, $2),
    updated_at = $2
where id = $1 and status = 'paid'`, id, now.UTC())
	if err != nil {
		return fmt.Errorf("mark order granted: %w", err)
	}
	return nil
}

// MarkEventProcessed marks an event processed after the grant and order state
// are durable.
func (s *PostgresStore) MarkEventProcessed(ctx context.Context, dedupeKey string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
update mailpay.events
set status = 'processed',
    processed_at = $2,
    last_error = ''
where dedupe_key = $1`, dedupeKey, now.UTC())
	if err != nil {
		return fmt.Errorf("mark event processed: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("event not found for processed update")
	}
	return nil
}

// MarkEventFailed records a retryable/persistent failure without touching an
// already-processed event.
func (s *PostgresStore) MarkEventFailed(ctx context.Context, dedupeKey, reason string) error {
	_, err := s.pool.Exec(ctx, `
update mailpay.events
set status = 'failed',
    last_error = $2
where dedupe_key = $1 and status <> 'processed'`, dedupeKey, reason)
	if err != nil {
		return fmt.Errorf("mark event failed: %w", err)
	}
	return nil
}
