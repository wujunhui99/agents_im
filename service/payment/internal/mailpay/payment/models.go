// Package payment implements the mailpay order state machine, pricing rules and
// quota fulfillment. Providers only create checkouts and verify webhooks; the
// mailbox service owns the granted quota.
package payment

import (
	"context"
	"time"
)

// Order statuses. Only pending, paid and granted are reachable through normal
// flows; expired and refunded are reserved for provider-driven/manual
// reconciliation and the uncontinued refund flow.
const (
	StatusPending  = "pending"
	StatusPaid     = "paid"
	StatusGranted  = "granted"
	StatusFailed   = "failed"
	StatusExpired  = "expired"
	StatusRefunded = "refunded"
)

// Event processing statuses.
const (
	EventProcessing = "processing"
	EventProcessed  = "processed"
	EventFailed     = "failed"
)

// Order is one mailpay order row. Amounts are integer cents and the unit price,
// quantity, amount and term are snapshotted when the order is created.
type Order struct {
	ID                  string
	BuyerAccountID      string
	BuyerEmail          string
	OwnerAccountID      string
	AgentID             string
	Quantity            int
	UnitPriceCents      int64
	AmountCents         int64
	Currency            string
	TermMonths          int
	Provider            string
	ProviderSessionID   string
	CheckoutURL         string
	ExpiresAt           *time.Time
	Status              string
	ProviderOrderID     string
	ProviderPaymentID   string
	GrantIdempotencyKey string
	FailureReason       string
	CreatedAt           time.Time
	UpdatedAt           time.Time
	PaidAt              *time.Time
	GrantedAt           *time.Time
}

// Event is one deduplicated provider webhook event. Payload holds a sanitized
// (no buyer email/raw request) normalized event for reconciliation.
type Event struct {
	DedupeKey string
	Provider  string
	EventType string
	EventID   string
	OrderID   string
	Payload   []byte
}

// EventState is the result of claiming an event for processing.
type EventState struct {
	Status   string
	Attempts int
}

// Store is the persistence port consumed by the payment service.
type Store interface {
	CreateOrder(ctx context.Context, order Order) error
	GetOrder(ctx context.Context, id string) (Order, bool, error)
	UpdateOrderCheckout(ctx context.Context, id, sessionID, checkoutURL string, expiresAt *time.Time, now time.Time) error
	MarkOrderFailed(ctx context.Context, id, reason string, now time.Time) error
	ClaimEvent(ctx context.Context, event Event) (EventState, error)
	RecordProviderPayment(ctx context.Context, id, providerOrderID, providerPaymentID, grantIdempotencyKey string, now time.Time) error
	MarkOrderGranted(ctx context.Context, id string, now time.Time) error
	MarkEventProcessed(ctx context.Context, dedupeKey string, now time.Time) error
	MarkEventFailed(ctx context.Context, dedupeKey, reason string) error
}

// CatalogProvider is one provider entry in the internal catalog.
type CatalogProvider struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

// Catalog is the internal /internal/catalog payload. Prices are rendered from
// integer cents.
type Catalog struct {
	UnitPriceUSD    string            `json:"unit_price_usd"`
	MinQuantity     int               `json:"min_quantity"`
	TermMonths      int               `json:"term_months"`
	Currency        string            `json:"currency"`
	Providers       []CatalogProvider `json:"providers"`
	DefaultProvider string            `json:"default_provider"`
}

// CreateOrderInput is the validated request for a new order. It deliberately
// has no amount or price field: those are always derived server-side.
type CreateOrderInput struct {
	BuyerAccountID string `json:"buyer_account_id"`
	BuyerEmail     string `json:"buyer_email"`
	OwnerAccountID string `json:"owner_account_id"`
	AgentID        string `json:"agent_id"`
	Quantity       int    `json:"quantity"`
	Provider       string `json:"provider"`
}

// GrantRequest is the mailbox service's internal grant contract.
type GrantRequest struct {
	OwnerAccountID string
	AgentID        string
	Quantity       int
	OrderID        string
	BuyerAccountID string
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
}
