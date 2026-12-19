package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// eventClaimStaleAfter lets a retried provider webhook take over a claim left
// behind by a crashed process. In-flight duplicates inside this window get 503
// so provider retries do not race the credit grant.
const eventClaimStaleAfter = 2 * time.Minute

// PostgresStore is the PostgreSQL payment ledger.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("payment: datasource is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("payment: parse datasource: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("payment: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("payment: ping postgres: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("payment: store is not configured")
	}
	return s.pool.Ping(ctx)
}

const topupColumns = `
	id, kind, plan, buyer_identity, buyer_email,
	amount_usd::text, amount_cny::text, currency, points_per_usd, usd_to_cny,
	credit_amount, environment, status, checkout_url, expires_at,
	order_id, payment_id, provider, provider_session_id, provider_metadata,
	created_at, completed_at`

func scanTopup(row pgx.Row) (*Topup, error) {
	var t Topup
	var metadata []byte
	if err := row.Scan(
		&t.ID, &t.Kind, &t.Plan, &t.BuyerIdentity, &t.BuyerEmail,
		&t.AmountUSD, &t.AmountCNY, &t.Currency, &t.PointsPerUSD, &t.USDToCNY,
		&t.CreditAmount, &t.Environment, &t.Status, &t.CheckoutURL, &t.ExpiresAt,
		&t.OrderID, &t.PaymentID, &t.Provider, &t.ProviderSessionID, &metadata,
		&t.CreatedAt, &t.CompletedAt,
	); err != nil {
		return nil, err
	}
	if len(metadata) > 0 {
		_ = json.Unmarshal(metadata, &t.ProviderMetadata)
	}
	if t.ProviderMetadata == nil {
		t.ProviderMetadata = map[string]string{}
	}
	return &t, nil
}

func (s *PostgresStore) InsertTopup(ctx context.Context, t *Topup) error {
	metadata := t.ProviderMetadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("payment: marshal provider metadata: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO payment_topups (
			id, kind, plan, buyer_identity, buyer_email,
			amount_usd, amount_cny, currency, points_per_usd, usd_to_cny,
			credit_amount, environment, status, checkout_url, expires_at,
			order_id, payment_id, provider, provider_session_id, provider_metadata,
			created_at, completed_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6::text::numeric, $7::text::numeric, $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19, $20::text::jsonb,
			$21, $22
		)`,
		t.ID, t.Kind, t.Plan, t.BuyerIdentity, t.BuyerEmail,
		t.AmountUSD, t.AmountCNY, t.Currency, t.PointsPerUSD, t.USDToCNY,
		t.CreditAmount, t.Environment, t.Status, t.CheckoutURL, t.ExpiresAt,
		t.OrderID, t.PaymentID, t.Provider, t.ProviderSessionID, string(metadataJSON),
		t.CreatedAt, t.CompletedAt,
	)
	if err != nil {
		return fmt.Errorf("payment: insert topup: %w", err)
	}
	return nil
}

func (s *PostgresStore) GetTopup(ctx context.Context, id string) (*Topup, error) {
	t, err := scanTopup(s.pool.QueryRow(ctx, `SELECT `+topupColumns+` FROM payment_topups WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &ErrNotFound{ID: id}
		}
		return nil, fmt.Errorf("payment: get topup: %w", err)
	}
	return t, nil
}

// ClaimEvent atomically claims a webhook dedupe key. A processed key is
// acknowledged without work; an in-flight key inside the stale window asks the
// provider to retry (503). A stale claim can be taken over.
func (s *PostgresStore) ClaimEvent(ctx context.Context, dedupeKey, providerName, eventType, eventID string, now time.Time) (EventClaimState, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ClaimInProgress, fmt.Errorf("payment: begin claim event: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		INSERT INTO payment_events (dedupe_key, provider, event_type, event_id, status, claimed_at)
		VALUES ($1, $2, $3, $4, 'processing', $5)
		ON CONFLICT (dedupe_key) DO NOTHING`,
		dedupeKey, providerName, eventType, eventID, now)
	if err != nil {
		return ClaimInProgress, fmt.Errorf("payment: claim event insert: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return ClaimInProgress, fmt.Errorf("payment: commit claim event: %w", err)
		}
		return ClaimAcquired, nil
	}

	var status string
	var claimedAt time.Time
	err = tx.QueryRow(ctx, `SELECT status, claimed_at FROM payment_events WHERE dedupe_key = $1 FOR UPDATE`, dedupeKey).Scan(&status, &claimedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ClaimInProgress, fmt.Errorf("payment: event claim disappeared: %s", dedupeKey)
		}
		return ClaimInProgress, fmt.Errorf("payment: read event claim: %w", err)
	}
	if status == "processed" {
		if err := tx.Commit(ctx); err != nil {
			return ClaimInProgress, fmt.Errorf("payment: commit processed claim: %w", err)
		}
		return ClaimAlreadyProcessed, nil
	}
	if now.Sub(claimedAt) < eventClaimStaleAfter {
		if err := tx.Commit(ctx); err != nil {
			return ClaimInProgress, fmt.Errorf("payment: commit in-progress claim: %w", err)
		}
		return ClaimInProgress, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE payment_events SET claimed_at = $2, attempts = attempts + 1 WHERE dedupe_key = $1`, dedupeKey, now); err != nil {
		return ClaimInProgress, fmt.Errorf("payment: take over stale event claim: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ClaimInProgress, fmt.Errorf("payment: commit stale claim takeover: %w", err)
	}
	return ClaimAcquired, nil
}

func (s *PostgresStore) MarkEventProcessed(ctx context.Context, dedupeKey string) error {
	_, err := s.pool.Exec(ctx, `UPDATE payment_events SET status = 'processed', processed_at = now() WHERE dedupe_key = $1`, dedupeKey)
	if err != nil {
		return fmt.Errorf("payment: mark event processed: %w", err)
	}
	return nil
}

// ReleaseEventClaim deletes an unprocessed claim so the provider's next retry
// can try again (e.g. after a transient credit-grant failure).
func (s *PostgresStore) ReleaseEventClaim(ctx context.Context, dedupeKey string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM payment_events WHERE dedupe_key = $1 AND status = 'processing'`, dedupeKey)
	if err != nil {
		return fmt.Errorf("payment: release event claim: %w", err)
	}
	return nil
}

// FinishEvent marks the event processed and (optionally) the referenced top-up
// completed in one transaction.
func (s *PostgresStore) FinishEvent(ctx context.Context, dedupeKey string, topup *FinalizeTopup) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("payment: begin finish event: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topupID := ""
	if topup != nil {
		topupID = topup.TopupID
		tag, err := tx.Exec(ctx, `
			UPDATE payment_topups
			SET status = 'completed',
				order_id = CASE WHEN $2 <> '' THEN $2 ELSE order_id END,
				payment_id = CASE WHEN $3 <> '' THEN $3 ELSE payment_id END,
				completed_at = COALESCE(completed_at, $4),
				updated_at = now()
			WHERE id = $1`,
			topup.TopupID, topup.OrderID, topup.PaymentID, topup.CompletedAt)
		if err != nil {
			return fmt.Errorf("payment: complete topup: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return &ErrNotFound{ID: topup.TopupID}
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE payment_events
		SET status = 'processed', processed_at = now(),
			topup_id = CASE WHEN $2 <> '' THEN $2 ELSE topup_id END
		WHERE dedupe_key = $1`, dedupeKey, topupID)
	if err != nil {
		return fmt.Errorf("payment: mark event processed: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("payment: commit finish event: %w", err)
	}
	return nil
}

// ListPendingAlipayTopups returns recent pending Alipay top-ups for active
// trade-query reconciliation.
func (s *PostgresStore) ListPendingAlipayTopups(ctx context.Context, limit int) ([]*Topup, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `SELECT `+topupColumns+`
		FROM payment_topups
		WHERE provider = 'alipay' AND status = 'pending' AND created_at > now() - interval '24 hours'
		ORDER BY created_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("payment: list pending alipay topups: %w", err)
	}
	defer rows.Close()
	var out []*Topup
	for rows.Next() {
		t, err := scanTopup(rows)
		if err != nil {
			return nil, fmt.Errorf("payment: scan pending alipay topup: %w", err)
		}
		out = append(out, t)
	}
	if rows.Err() != nil {
		return nil, fmt.Errorf("payment: iterate pending alipay topups: %w", rows.Err())
	}
	return out, nil
}

// InsertTopupIfAbsent imports one legacy JSON topup idempotently. It is used
// only by the one-time JSON -> PostgreSQL compatibility importer; normal
// checkout writes still use InsertTopup.
func (s *PostgresStore) InsertTopupIfAbsent(ctx context.Context, t *Topup) (bool, error) {
	metadata := t.ProviderMetadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return false, fmt.Errorf("payment: marshal legacy metadata: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO payment_topups (
			id, kind, plan, buyer_identity, buyer_email,
			amount_usd, amount_cny, currency, points_per_usd, usd_to_cny,
			credit_amount, environment, status, checkout_url, expires_at,
			order_id, payment_id, provider, provider_session_id, provider_metadata,
			created_at, completed_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6::text::numeric, $7::text::numeric, $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19, $20::text::jsonb,
			$21, $22
		) ON CONFLICT (id) DO NOTHING`,
		t.ID, t.Kind, t.Plan, t.BuyerIdentity, t.BuyerEmail,
		t.AmountUSD, t.AmountCNY, t.Currency, t.PointsPerUSD, t.USDToCNY,
		t.CreditAmount, t.Environment, t.Status, t.CheckoutURL, t.ExpiresAt,
		t.OrderID, t.PaymentID, t.Provider, t.ProviderSessionID, string(metadataJSON),
		t.CreatedAt, t.CompletedAt,
	)
	if err != nil {
		return false, fmt.Errorf("payment: import legacy topup: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// InsertLegacyProcessedEvent imports one old events.json dedupe key as
// already processed (idempotent). Keys keep their historic shape so retired
// Node and Go instances agree on replays during rollback.
func (s *PostgresStore) InsertLegacyProcessedEvent(ctx context.Context, dedupeKey, providerName, eventType, eventID string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO payment_events (dedupe_key, provider, event_type, event_id, status, claimed_at, processed_at)
		VALUES ($1, $2, $3, $4, 'processed', now(), now())
		ON CONFLICT (dedupe_key) DO NOTHING`, dedupeKey, providerName, eventType, eventID)
	if err != nil {
		return fmt.Errorf("payment: import legacy event: %w", err)
	}
	return nil
}
