package store

import (
	"errors"
	"time"
)

// Agent entitlement statuses accepted from the subscription service.
const (
	AgentEntitlementStatusActive  = "active"
	AgentEntitlementStatusRevoked = "revoked"
)

// Agent seat bounds accepted by the internal entitlement API and migration 055.
const (
	MinAgentSeats = 0
	MaxAgentSeats = 10000
)

// DefaultAgentOwnerFreeQuota is the fallback free owned-Agent quota when the
// configured value is unset/non-positive (mirrors pkg/config default 3).
const DefaultAgentOwnerFreeQuota = 3

// ErrAgentSuspended reports that authorization/token issuance targets an owned
// Agent whose owner quota reconciliation set agent_owners.suspended_at.
var ErrAgentSuspended = errors.New("oauth store: agent is suspended")

// ErrIdempotencyConflict reports that an idempotency_key is already bound to a
// different owner's entitlement row.
var ErrIdempotencyConflict = errors.New("oauth store: idempotency key conflict")

// ErrOwnerNotFound reports that a hum_ public id has no human account.
var ErrOwnerNotFound = errors.New("oauth store: owner account not found")

// AgentOwnerEntitlement is one owner's paid Agent seat snapshot (migration 055).
type AgentOwnerEntitlement struct {
	OwnerAccountID string
	SubscriptionID string
	AgentSeats     int
	Status         string
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
	UpdatedAt      time.Time
}

// EffectiveSeats returns the paid seats contributed at now: status=active and
// starts_at <= now < expires_at, otherwise zero.
func (e *AgentOwnerEntitlement) EffectiveSeats(now time.Time) int {
	if e == nil || e.Status != AgentEntitlementStatusActive {
		return 0
	}
	if now.Before(e.StartsAt) || !now.Before(e.ExpiresAt) {
		return 0
	}
	return e.AgentSeats
}

// AgentEntitlementInput is the validated subscription grant payload.
type AgentEntitlementInput struct {
	OwnerPublicID  string
	SubscriptionID string
	AgentSeats     int
	Status         string
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
}

// AgentEntitlementResult is the current entitlement projection returned by the
// internal API and used by the authorize page.
type AgentEntitlementResult struct {
	OwnerAccountID      string
	OwnerPublicID       string
	Entitlement         *AgentOwnerEntitlement
	EffectiveAgentLimit int
	// SuspendedAgents lists every currently suspended owned Agent public id in
	// ownership order (created_at asc, agent_account_id asc).
	SuspendedAgents []string
}

// NormalizeFreeQuota mirrors the configured AGENT_OWNER_FREE_QUOTA default.
func NormalizeFreeQuota(freeQuota int) int {
	if freeQuota <= 0 {
		return DefaultAgentOwnerFreeQuota
	}
	return freeQuota
}

// EffectiveAgentQuota returns freeQuota + active paid seats at now.
func EffectiveAgentQuota(freeQuota int, entitlement *AgentOwnerEntitlement, now time.Time) int {
	return NormalizeFreeQuota(freeQuota) + entitlement.EffectiveSeats(now)
}

// EffectiveAgentQuotaFromSeats returns freeQuota + already-resolved effective seats.
func EffectiveAgentQuotaFromSeats(freeQuota, effectiveSeats int) int {
	if effectiveSeats < 0 {
		effectiveSeats = 0
	}
	return NormalizeFreeQuota(freeQuota) + effectiveSeats
}
