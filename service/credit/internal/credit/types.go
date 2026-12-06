// Package credit implements the prepaid credit domain: expiring grants, a
// real-time balance and an append-only ledger. It is deliberately independent
// from the RPC services and talks only to PostgreSQL.
package credit

import "time"

// GrantKind distinguishes expiring credit from permanent credit. Both live in
// the same credit_grant table.
type GrantKind string

const (
	GrantKindExpiring  GrantKind = "expiring"
	GrantKindPermanent GrantKind = "permanent"
)

// Valid reports whether k is a supported grant kind.
func (k GrantKind) Valid() bool {
	return k == GrantKindExpiring || k == GrantKindPermanent
}

// OwnerType is the kind of account that owns a credit balance. The API uses
// "user" for human accounts (the JWT account kind is "human").
type OwnerType string

const (
	OwnerTypeUser  OwnerType = "user"
	OwnerTypeAgent OwnerType = "agent"
	OwnerTypeOrg   OwnerType = "org"
)

// Valid reports whether t is a supported owner type.
func (t OwnerType) Valid() bool {
	switch t {
	case OwnerTypeUser, OwnerTypeAgent, OwnerTypeOrg:
		return true
	default:
		return false
	}
}

// Account is the real-time balance of one (owner, currency).
type Account struct {
	AccountID string `json:"account_id"`
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	Currency  string `json:"currency"`
	// Total/Available/Frozen/Used use the table-style *_amount names in JSON so
	// balance responses match the database and the credit-service doc.
	Total     string `json:"total_amount"`
	Available string `json:"available_amount"`
	// PermanentAvailable / ExpiringAvailable are populated by balance,
	// reconcile and first-run mutation responses. Replay responses leave them
	// empty because the ledger does not snapshot the split.
	PermanentAvailable string     `json:"permanent_available,omitempty"`
	ExpiringAvailable  string     `json:"expiring_available,omitempty"`
	Frozen             string     `json:"frozen_amount"`
	Used               string     `json:"used_amount"`
	Version            int64      `json:"version"`
	UpdatedAt          time.Time  `json:"updated_at"`
	NextExpiryAt       *time.Time `json:"next_expiry_at"`
}

// Grant describes one credit grant (expiring or permanent).
type Grant struct {
	GrantID   string     `json:"grant_id"`
	GrantKind string     `json:"grant_kind"`
	Amount    string     `json:"amount"`
	ExpiresAt *time.Time `json:"expires_at"`
	Status    string     `json:"status"`
}

// Allocation is the part of one operation applied to one grant. FEFO returns
// allocations in expires_at order.
type Allocation struct {
	GrantID   string     `json:"grant_id"`
	GrantKind string     `json:"grant_kind"`
	Amount    string     `json:"amount"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// GrantInput is the normalized admin grant request.
type GrantInput struct {
	OwnerType     string
	OwnerID       string
	Currency      string
	Amount        string
	GrantKind     string
	ExpiresInDays int
	// ExpiresAt pins an expiring grant to an absolute instant (subscription
	// period end). When set it wins over ExpiresInDays.
	ExpiresAt      *time.Time
	Reason         string
	IdempotencyKey string
	OperatorID     string
}

// GrantResult is returned for a new or replayed admin grant.
type GrantResult struct {
	Account  Account `json:"account"`
	Grant    Grant   `json:"grant"`
	Replayed bool    `json:"replayed"`
}

// RevokeInput is the normalized admin revoke request.
type RevokeInput struct {
	OwnerType      string
	OwnerID        string
	Currency       string
	Amount         string
	Reason         string
	IdempotencyKey string
	OperatorID     string
}

// RevokeResult is returned for a new or replayed admin revoke.
type RevokeResult struct {
	Account     Account      `json:"account"`
	Revoked     string       `json:"revoked"`
	Allocations []Allocation `json:"allocations"`
	Replayed    bool         `json:"replayed"`
}

// SpendInput is the normalized spend request. Its idempotency key is
// (BizType, BizID) and is recorded on every ledger row it produces.
type SpendInput struct {
	OwnerType  string
	OwnerID    string
	Currency   string
	Amount     string
	BizType    string
	BizID      string
	Reason     string
	OperatorID string
}

// SpendResult is returned for a new or replayed spend.
type SpendResult struct {
	Account     Account      `json:"account"`
	Spent       string       `json:"spent"`
	Allocations []Allocation `json:"allocations"`
	Replayed    bool         `json:"replayed"`
}

// ForceExpireInput is the admin force-expire request. GrantID is optional: when
// empty every grant with available credit is expired; when set only that grant
// is expired (it must belong to the account).
type ForceExpireInput struct {
	OwnerType      string
	OwnerID        string
	Currency       string
	GrantID        string
	Reason         string
	IdempotencyKey string
	OperatorID     string
}

// ForceExpireResult is returned for a new or replayed admin force-expire.
type ForceExpireResult struct {
	Account     Account      `json:"account"`
	Expired     string       `json:"expired"`
	Allocations []Allocation `json:"allocations"`
	Replayed    bool         `json:"replayed"`
}

// ReconcileInput identifies one account to reconcile from its ledger.
type ReconcileInput struct {
	OwnerType string
	OwnerID   string
	Currency  string
}

// LedgerBalance is the balance recomputed from ledger rows.
type LedgerBalance struct {
	Total     string `json:"total"`
	Available string `json:"available"`
	Frozen    string `json:"frozen"`
	Used      string `json:"used"`
}

// BalanceDifference is account minus ledger per field.
type BalanceDifference struct {
	Total     string `json:"total"`
	Available string `json:"available"`
	Frozen    string `json:"frozen"`
	Used      string `json:"used"`
}

// ReconcileResult is a read-only comparison of credit_account with the ledger.
type ReconcileResult struct {
	Account     Account           `json:"account"`
	Ledger      LedgerBalance     `json:"ledger"`
	Differences BalanceDifference `json:"differences"`
	Entries     int               `json:"entries"`
	Consistent  bool              `json:"consistent"`
}

// BalanceInput identifies one balance.
type BalanceInput struct {
	OwnerType string
	OwnerID   string
	Currency  string
}

// BalanceResult carries the real-time balance. A missing account returns an
// all-zero Account with an empty AccountID; reads never create accounts.
type BalanceResult struct {
	Account Account `json:"account"`
}

// LedgerInput identifies one ledger page. Cursor is decoded by the service.
type LedgerInput struct {
	OwnerType string
	OwnerID   string
	Currency  string
	Limit     int
	Cursor    *LedgerCursor
}

// LedgerEntry is one append-only ledger row.
type LedgerEntry struct {
	TxID           string    `json:"tx_id"`
	GrantID        string    `json:"grant_id,omitempty"`
	BizType        string    `json:"biz_type"`
	BizID          string    `json:"biz_id"`
	Direction      int16     `json:"direction"`
	Amount         string    `json:"amount"`
	BalanceAfter   string    `json:"balance_after"`
	AvailableAfter string    `json:"available_after"`
	OperatorID     string    `json:"operator_id,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// LedgerPage is one keyset page, newest first.
type LedgerPage struct {
	Items      []LedgerEntry `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
}
