package credit

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// LedgerCursor is the keyset position of a ledger page: the last row's
// (created_at, tx_id). Encoding it opaquely keeps clients from constructing
// invalid SQL bounds.
type LedgerCursor struct {
	CreatedAt time.Time `json:"t"`
	TxID      string    `json:"id"`
}

type ledgerCursorWire struct {
	CreatedAt string `json:"t"`
	TxID      string `json:"id"`
}

// EncodeLedgerCursor encodes a keyset position as base64url JSON.
func EncodeLedgerCursor(cursor LedgerCursor) string {
	payload := ledgerCursorWire{
		CreatedAt: cursor.CreatedAt.UTC().Format(time.RFC3339Nano),
		TxID:      cursor.TxID,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		// The wire struct contains only strings and cannot fail to marshal.
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeLedgerCursor decodes a cursor produced by EncodeLedgerCursor.
func DecodeLedgerCursor(raw string) (LedgerCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return LedgerCursor{}, fmt.Errorf("cursor is empty")
	}
	if len(raw) > 512 {
		return LedgerCursor{}, fmt.Errorf("cursor is too long")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return LedgerCursor{}, fmt.Errorf("cursor is not valid base64url: %w", err)
	}
	var payload ledgerCursorWire
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return LedgerCursor{}, fmt.Errorf("cursor is not valid JSON: %w", err)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(payload.CreatedAt))
	if err != nil {
		return LedgerCursor{}, fmt.Errorf("cursor timestamp is invalid: %w", err)
	}
	txID := strings.TrimSpace(payload.TxID)
	if txID == "" || len(txID) > 64 {
		return LedgerCursor{}, fmt.Errorf("cursor tx_id is invalid")
	}
	return LedgerCursor{CreatedAt: createdAt.UTC(), TxID: txID}, nil
}
