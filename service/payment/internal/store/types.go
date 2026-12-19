// Package store persists payment top-ups and webhook dedupe state in
// PostgreSQL (no JSON ledger files, no emptyDir).
package store

import (
	"context"
	"time"
)

const (
	KindTopup        = "topup"
	KindSubscription = "subscription"

	StatusPending   = "pending"
	StatusCompleted = "completed"
)

// Topup is one checkout and its eventual credit grant state.
type Topup struct {
	ID                string
	Kind              string
	Plan              string
	BuyerIdentity     string
	BuyerEmail        string
	AmountUSD         string
	AmountCNY         string
	Currency          string
	PointsPerUSD      int64
	USDToCNY          string
	CreditAmount      int64
	Environment       string
	Status            string
	CheckoutURL       string
	ExpiresAt         *time.Time
	OrderID           string
	PaymentID         string
	Provider          string
	ProviderSessionID string
	ProviderMetadata  map[string]string
	CreatedAt         time.Time
	CompletedAt       *time.Time
}

// EventClaimState is the outcome of attempting to claim a webhook dedupe key.
type EventClaimState int

const (
	ClaimAcquired EventClaimState = iota
	ClaimAlreadyProcessed
	ClaimInProgress
)

// FinalizeTopup describes the optional top-up update performed atomically with
// marking an event processed.
type FinalizeTopup struct {
	TopupID     string
	OrderID     string
	PaymentID   string
	CompletedAt time.Time
}

// Repository is the persistence contract used by the payment service.
type Repository interface {
	InsertTopup(ctx context.Context, t *Topup) error
	GetTopup(ctx context.Context, id string) (*Topup, error)
	ClaimEvent(ctx context.Context, dedupeKey, providerName, eventType, eventID string, now time.Time) (EventClaimState, error)
	MarkEventProcessed(ctx context.Context, dedupeKey string) error
	ReleaseEventClaim(ctx context.Context, dedupeKey string) error
	FinishEvent(ctx context.Context, dedupeKey string, topup *FinalizeTopup) error
	ListPendingAlipayTopups(ctx context.Context, limit int) ([]*Topup, error)
	Ping(ctx context.Context) error
	Close()
}

// ErrNotFound is returned by GetTopup when no row exists.
type ErrNotFound struct{ ID string }

func (e *ErrNotFound) Error() string { return "topup not found: " + e.ID }
