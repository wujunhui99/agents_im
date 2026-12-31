package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const entitlementColumns = `owner_account_id, subscription_id, agent_seats, status, starts_at, expires_at, idempotency_key, updated_at`

type entitlementQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type entitlementScanner interface {
	Scan(dest ...any) error
}

func scanAgentOwnerEntitlement(scanner entitlementScanner) (*AgentOwnerEntitlement, error) {
	var ent AgentOwnerEntitlement
	if err := scanner.Scan(
		&ent.OwnerAccountID, &ent.SubscriptionID, &ent.AgentSeats, &ent.Status,
		&ent.StartsAt, &ent.ExpiresAt, &ent.IdempotencyKey, &ent.UpdatedAt,
	); err != nil {
		return nil, err
	}
	ent.StartsAt = ent.StartsAt.UTC()
	ent.ExpiresAt = ent.ExpiresAt.UTC()
	ent.UpdatedAt = ent.UpdatedAt.UTC()
	return &ent, nil
}

func findAgentOwnerEntitlement(ctx context.Context, q entitlementQuerier, ownerAccountID string) (*AgentOwnerEntitlement, error) {
	return scanAgentOwnerEntitlement(q.QueryRowContext(ctx, `
select `+entitlementColumns+`
from agent_owner_entitlements
where owner_account_id = $1`, ownerAccountID))
}

// EffectiveAgentLimit returns freeQuota + active paid seats within the
// entitlement time window at now.
func (p *Postgres) EffectiveAgentLimit(ctx context.Context, ownerAccountID string, freeQuota int, now time.Time) (int, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if ownerAccountID == "" {
		return NormalizeFreeQuota(freeQuota), nil
	}
	var paidSeats int
	err := p.db.QueryRowContext(ctx, `
select coalesce((
  select agent_seats from agent_owner_entitlements
  where owner_account_id = $1 and status = 'active' and starts_at <= $2 and expires_at > $2
), 0)`, ownerAccountID, now).Scan(&paidSeats)
	if err != nil {
		return 0, fmt.Errorf("oauth store: effective agent limit: %w", err)
	}
	return EffectiveAgentQuotaFromSeats(freeQuota, paidSeats), nil
}

// IsAgentSuspended reports whether an owned Agent has agent_owners.suspended_at set.
func (p *Postgres) IsAgentSuspended(ctx context.Context, agentAccountID string) (bool, error) {
	agentAccountID = strings.TrimSpace(agentAccountID)
	if agentAccountID == "" {
		return false, nil
	}
	var suspended bool
	err := p.db.QueryRowContext(ctx, `
select exists(
  select 1
  from agent_owners o
  join accounts a on a.account_id = o.agent_account_id
  where (a.account_id = $1 or a.public_id = $1)
    and a.account_type = 2
    and o.suspended_at is not null
)`, agentAccountID).Scan(&suspended)
	if err != nil {
		return false, fmt.Errorf("oauth store: check agent suspension: %w", err)
	}
	return suspended, nil
}

// IsOwnedAgent reports whether the Agent account belongs to a human through
// agent_owners. The reference may be the internal account id or agt_ public id.
func (p *Postgres) IsOwnedAgent(ctx context.Context, agentAccountID string) (bool, error) {
	agentAccountID = strings.TrimSpace(agentAccountID)
	if agentAccountID == "" {
		return false, nil
	}
	var owned bool
	err := p.db.QueryRowContext(ctx, `
select exists(
  select 1
  from agent_owners o
  join accounts a on a.account_id = o.agent_account_id
  where (a.account_id = $1 or a.public_id = $1)
    and a.account_type = 2
)`, agentAccountID).Scan(&owned)
	if err != nil {
		return false, fmt.Errorf("oauth store: check agent ownership: %w", err)
	}
	return owned, nil
}

type ownedAgentForReconcile struct {
	agentAccountID string
	publicID       string
	suspendedAt    sql.NullTime
}

// UpsertAgentOwnerEntitlementAndReconcile applies one subscription grant and
// reconciles suspensions in a single transaction while locking the owner row.
func (p *Postgres) UpsertAgentOwnerEntitlementAndReconcile(ctx context.Context, input AgentEntitlementInput, freeQuota int, now time.Time) (*AgentEntitlementResult, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("oauth store: begin entitlement sync: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var ownerAccountID, ownerPublicID string
	err = tx.QueryRowContext(ctx, `
select account_id, public_id from accounts
where public_id = $1 and account_type <> 2
for update`, input.OwnerPublicID).Scan(&ownerAccountID, &ownerPublicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOwnerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: resolve owner account: %w", err)
	}
	if ownerPublicID != input.OwnerPublicID {
		return nil, ErrOwnerNotFound
	}

	existing, err := findAgentOwnerEntitlement(ctx, tx, ownerAccountID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("oauth store: read current entitlement: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		existing = nil
	}

	var entitlement *AgentOwnerEntitlement
	switch {
	case existing != nil && existing.IdempotencyKey == input.IdempotencyKey:
		// Same key replay: return the current persisted state (never rewrite).
		entitlement = existing
	case existing == nil:
		entitlement, err = scanAgentOwnerEntitlement(tx.QueryRowContext(ctx, `
insert into agent_owner_entitlements
  (owner_account_id, subscription_id, agent_seats, status, starts_at, expires_at, idempotency_key, updated_at)
values ($1, $2, $3, $4, $5, $6, $7, now())
returning owner_account_id, subscription_id, agent_seats, status, starts_at, expires_at, idempotency_key, updated_at`,
			ownerAccountID, input.SubscriptionID, input.AgentSeats, input.Status, input.StartsAt, input.ExpiresAt, input.IdempotencyKey))
		if err != nil {
			if isUniqueViolation(err) {
				return nil, ErrIdempotencyConflict
			}
			return nil, fmt.Errorf("oauth store: insert entitlement: %w", err)
		}
	default:
		// A new subscription replaces the owner's current entitlement snapshot.
		entitlement, err = scanAgentOwnerEntitlement(tx.QueryRowContext(ctx, `
update agent_owner_entitlements
set subscription_id = $2, agent_seats = $3, status = $4, starts_at = $5, expires_at = $6,
    idempotency_key = $7, updated_at = now()
where owner_account_id = $1
returning owner_account_id, subscription_id, agent_seats, status, starts_at, expires_at, idempotency_key, updated_at`,
			ownerAccountID, input.SubscriptionID, input.AgentSeats, input.Status, input.StartsAt, input.ExpiresAt, input.IdempotencyKey))
		if err != nil {
			if isUniqueViolation(err) {
				return nil, ErrIdempotencyConflict
			}
			return nil, fmt.Errorf("oauth store: update entitlement: %w", err)
		}
	}

	limit := EffectiveAgentQuota(freeQuota, entitlement, now)
	agents, err := listOwnedAgentsForReconcile(ctx, tx, ownerAccountID)
	if err != nil {
		return nil, err
	}
	suspendedAgents := make([]string, 0)
	for index, agent := range agents {
		if index < limit {
			if agent.suspendedAt.Valid {
				if _, err := tx.ExecContext(ctx, `
update agent_owners set suspended_at = null
where agent_account_id = $1`, agent.agentAccountID); err != nil {
					return nil, fmt.Errorf("oauth store: unsuspend agent: %w", err)
				}
			}
			continue
		}
		if !agent.suspendedAt.Valid {
			if _, err := tx.ExecContext(ctx, `
update agent_owners set suspended_at = $2
where agent_account_id = $1`, agent.agentAccountID, now); err != nil {
				return nil, fmt.Errorf("oauth store: suspend agent: %w", err)
			}
		}
		// Preserve an existing suspended_at timestamp on subsequent syncs.
		suspendedAgents = append(suspendedAgents, agent.publicID)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("oauth store: commit entitlement sync: %w", err)
	}
	return &AgentEntitlementResult{
		OwnerAccountID:      ownerAccountID,
		OwnerPublicID:       ownerPublicID,
		Entitlement:         entitlement,
		EffectiveAgentLimit: limit,
		SuspendedAgents:     suspendedAgents,
	}, nil
}

func listOwnedAgentsForReconcile(ctx context.Context, tx *sql.Tx, ownerAccountID string) ([]ownedAgentForReconcile, error) {
	rows, err := tx.QueryContext(ctx, `
select a.account_id, a.public_id, o.suspended_at
from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
where o.owner_account_id = $1
order by o.created_at asc, a.account_id asc
for update of o`, ownerAccountID)
	if err != nil {
		return nil, fmt.Errorf("oauth store: list owned agents for reconcile: %w", err)
	}
	defer rows.Close()
	out := make([]ownedAgentForReconcile, 0)
	for rows.Next() {
		var row ownedAgentForReconcile
		if err := rows.Scan(&row.agentAccountID, &row.publicID, &row.suspendedAt); err != nil {
			return nil, fmt.Errorf("oauth store: scan owned agent for reconcile: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oauth store: iterate owned agents for reconcile: %w", err)
	}
	return out, nil
}

// FindAgentOwnerEntitlement reads the current entitlement and suspension state
// for one hum_ owner without modifying anything.
func (p *Postgres) FindAgentOwnerEntitlement(ctx context.Context, ownerPublicID string, freeQuota int, now time.Time) (*AgentEntitlementResult, error) {
	var ownerAccountID, resolvedPublicID string
	err := p.db.QueryRowContext(ctx, `
select account_id, public_id from accounts
where public_id = $1 and account_type <> 2`, ownerPublicID).Scan(&ownerAccountID, &resolvedPublicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOwnerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: resolve owner account: %w", err)
	}
	entitlement, err := findAgentOwnerEntitlement(ctx, p.db, ownerAccountID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("oauth store: read entitlement: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		entitlement = nil
	}
	limit := EffectiveAgentQuota(freeQuota, entitlement, now)
	rows, err := p.db.QueryContext(ctx, `
select a.public_id
from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
where o.owner_account_id = $1 and o.suspended_at is not null
order by o.created_at asc, a.account_id asc`, ownerAccountID)
	if err != nil {
		return nil, fmt.Errorf("oauth store: list suspended agents: %w", err)
	}
	defer rows.Close()
	suspendedAgents := make([]string, 0)
	for rows.Next() {
		var publicID string
		if err := rows.Scan(&publicID); err != nil {
			return nil, fmt.Errorf("oauth store: scan suspended agent: %w", err)
		}
		suspendedAgents = append(suspendedAgents, publicID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oauth store: iterate suspended agents: %w", err)
	}
	return &AgentEntitlementResult{
		OwnerAccountID:      ownerAccountID,
		OwnerPublicID:       resolvedPublicID,
		Entitlement:         entitlement,
		EffectiveAgentLimit: limit,
		SuspendedAgents:     suspendedAgents,
	}, nil
}
