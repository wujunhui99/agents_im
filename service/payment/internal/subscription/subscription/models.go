package subscription

import (
	"context"
	"errors"
	"time"
)

// Subscription statuses. Live statuses occupy the owner's single subscription
// slot; pending checkout does not.
const (
	StatusPending         = "pending"
	StatusActive          = "active"
	StatusScheduledCancel = "scheduled_cancel"
	StatusPastDue         = "past_due"
	StatusUnpaid          = "unpaid"
	StatusPaused          = "paused"
	StatusCanceled        = "canceled"
	StatusExpired         = "expired"
)

// Entitlement sync targets and states.
const (
	TargetIdentity = "identity"
	TargetMailbox  = "mailbox"

	SyncPending    = "pending"
	SyncSynced     = "synced"
	SyncSuperseded = "superseded"

	EntitlementActive  = "active"
	EntitlementRevoked = "revoked"
)

// Webhook event ledger statuses.
const (
	EventProcessing = "processing"
	EventProcessed  = "processed"
	EventFailed     = "failed"
)

// Store sentinel errors.
var (
	ErrVersionConflict        = errors.New("subscription version conflict")
	ErrLiveSubscriptionExists = errors.New("live subscription already exists")
)

// LiveStatus reports whether a status occupies the owner's single active
// subscription slot (blocks a new checkout).
func LiveStatus(status string) bool {
	switch status {
	case StatusActive, StatusScheduledCancel, StatusPastDue, StatusUnpaid, StatusPaused:
		return true
	default:
		return false
	}
}

// Subscription is one internal subscription row.
type Subscription struct {
	ID                      string
	OwnerAccountID          string
	OwnerEmail              string
	Plan                    string
	PendingPlan             string
	Status                  string
	Provider                string
	ProviderSessionID       string
	ProviderSubscriptionID  string
	ProviderCustomerID      string
	ProviderProductID       string
	CheckoutURL             string
	CurrentPeriodStart      *time.Time
	CurrentPeriodEnd        *time.Time
	CancelAtPeriodEnd       bool
	PendingDowngradeApplied bool
	RevokedAt               *time.Time
	LastEventAt             *time.Time
	LastEventID             string
	Version                 int64
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

// Clone returns a deep-enough copy for state machine mutation.
func (s Subscription) Clone() Subscription {
	out := s
	out.CurrentPeriodStart = copyTime(s.CurrentPeriodStart)
	out.CurrentPeriodEnd = copyTime(s.CurrentPeriodEnd)
	out.RevokedAt = copyTime(s.RevokedAt)
	out.LastEventAt = copyTime(s.LastEventAt)
	return out
}

func copyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := value.UTC()
	return &copied
}

// Event is a claimed webhook event ledger row.
type Event struct {
	ID                     string
	Type                   string
	SubscriptionID         string
	ProviderSubscriptionID string
	OwnerAccountID         string
	CreatedAt              time.Time
	Payload                []byte
}

// EventState is the claimed ledger state.
type EventState struct {
	Status   string
	Attempts int
}

// CreateCheckoutInput is the internal checkout request.
type CreateCheckoutInput struct {
	OwnerAccountID string `json:"owner_account_id"`
	OwnerEmail     string `json:"owner_email"`
	Plan           string `json:"plan"`
}

// UpgradeInput is the internal upgrade request.
type UpgradeInput struct {
	OwnerAccountID string `json:"owner_account_id"`
	Plan           string `json:"plan"`
}

// OwnerInput is the internal cancel/resume/portal request.
type OwnerInput struct {
	OwnerAccountID string `json:"owner_account_id"`
}

// CheckoutResult is the checkout response payload.
type CheckoutResult struct {
	Subscription Subscription
	CheckoutURL  string
}

// SyncDesired is one deterministic desired entitlement state for a target.
type SyncDesired struct {
	Target         string
	SubscriptionID string
	OwnerAccountID string
	Plan           string
	Seats          int
	Status         string // active | revoked
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
}

// GrantSync is a persisted entitlement push row.
type GrantSync struct {
	ID int64
	SyncDesired
	SyncStatus string
	Attempts   int
	LastError  string
}

// Store is the persistence port used by the subscription service.
type Store interface {
	Ping(ctx context.Context) error
	CreatePendingSubscription(ctx context.Context, sub Subscription) error
	DeletePendingSubscription(ctx context.Context, id string) error
	UpdatePendingCheckout(ctx context.Context, id, sessionID, checkoutURL string, expiresAt *time.Time, now time.Time) error
	GetSubscription(ctx context.Context, id string) (Subscription, bool, error)
	GetByProviderSubscriptionID(ctx context.Context, providerSubID string) (Subscription, bool, error)
	GetLatestByOwner(ctx context.Context, ownerAccountID string) (Subscription, bool, error)
	GetLiveByOwner(ctx context.Context, ownerAccountID string) (Subscription, bool, error)
	ClaimEvent(ctx context.Context, event Event) (EventState, error)
	MarkEventProcessed(ctx context.Context, eventID string, now time.Time) error
	MarkEventFailed(ctx context.Context, eventID, reason string) error
	ApplyState(ctx context.Context, sub Subscription, expectedVersion int64, syncs []SyncDesired) ([]GrantSync, error)
	MarkSyncSynced(ctx context.Context, idempotencyKey string, now time.Time) error
	RecordSyncFailure(ctx context.Context, idempotencyKey, reason string, now time.Time) error
	ListPendingSync(ctx context.Context, limit int) ([]GrantSync, error)
	ListPendingSyncForSubscription(ctx context.Context, subscriptionID string) ([]GrantSync, error)
	ListExpiryCandidates(ctx context.Context, now time.Time) ([]Subscription, error)
	ListStalePending(ctx context.Context, cutoff time.Time) ([]Subscription, error)
	ListDowngradeCandidates(ctx context.Context, now time.Time) ([]Subscription, error)
}
