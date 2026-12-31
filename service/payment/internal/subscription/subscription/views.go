package subscription

import (
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
)

// Catalog is the fixed plan catalog with per-plan availability from config.
type Catalog struct {
	Currency string        `json:"currency"`
	Plans    []CatalogPlan `json:"plans"`
}

// CatalogPlan is one catalog entry (fixed public JSON contract).
type CatalogPlan struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	PriceUSD   string `json:"price_usd"`
	PriceCents int64  `json:"price_cents"`
	Agents     int    `json:"agents"`
	Mailboxes  int    `json:"mailboxes"`
	Available  bool   `json:"available"`
}

// Entitlements is the browser-safe served seat projection.
type Entitlements struct {
	Agents    int `json:"agents"`
	Mailboxes int `json:"mailboxes"`
}

// Projection is the browser-safe subscription projection (fixed JSON contract).
type Projection struct {
	ID                 string       `json:"id"`
	OwnerAccountID     string       `json:"owner_account_id"`
	Plan               string       `json:"plan"`
	PlanName           string       `json:"plan_name"`
	Status             string       `json:"status"`
	PendingPlan        *string      `json:"pending_plan"`
	CancelAtPeriodEnd  bool         `json:"cancel_at_period_end"`
	CurrentPeriodStart *string      `json:"current_period_start"`
	CurrentPeriodEnd   *string      `json:"current_period_end"`
	Entitlements       Entitlements `json:"entitlements"`
	CheckoutURL        *string      `json:"checkout_url"`
	CreatedAt          string       `json:"created_at"`
	UpdatedAt          string       `json:"updated_at"`
}

// Project converts a subscription row into its browser-safe projection. Seats
// are the served plan's seats; pending uses the requested plan's seats, and
// canceled/expired report zero. The status itself decides whether seats are
// actually granted downstream.
func Project(sub Subscription, now time.Time) Projection {
	plan, _ := plans.Get(sub.Plan)
	projection := Projection{
		ID:                 sub.ID,
		OwnerAccountID:     sub.OwnerAccountID,
		Plan:               sub.Plan,
		PlanName:           plan.Name,
		Status:             sub.Status,
		CancelAtPeriodEnd:  sub.CancelAtPeriodEnd,
		CurrentPeriodStart: formatTimePointer(sub.CurrentPeriodStart),
		CurrentPeriodEnd:   formatTimePointer(sub.CurrentPeriodEnd),
		CreatedAt:          formatTime(sub.CreatedAt),
		UpdatedAt:          formatTime(sub.UpdatedAt),
	}
	if sub.PendingPlan != "" {
		pending := sub.PendingPlan
		projection.PendingPlan = &pending
	}
	switch sub.Status {
	case StatusCanceled, StatusExpired:
		projection.Entitlements = Entitlements{}
	case StatusPending:
		projection.Entitlements = Entitlements{Agents: plan.AgentSeats, Mailboxes: plan.MailboxSeats}
	default:
		projection.Entitlements = Entitlements{Agents: plan.AgentSeats, Mailboxes: plan.MailboxSeats}
	}
	if sub.Status == StatusPending && sub.CheckoutURL != "" {
		url := sub.CheckoutURL
		projection.CheckoutURL = &url
	}
	return projection
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func formatTimePointer(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	text := t.UTC().Format(time.RFC3339)
	return &text
}
