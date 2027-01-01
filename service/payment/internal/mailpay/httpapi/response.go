package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
)

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

func writeAPIError(w http.ResponseWriter, status int, code, message, field string) {
	writeJSON(w, status, errorEnvelope{Error: apiError{Code: code, Message: message, Field: field}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type orderJSON struct {
	ID             string  `json:"id"`
	BuyerAccountID string  `json:"buyer_account_id"`
	OwnerAccountID string  `json:"owner_account_id"`
	AgentID        string  `json:"agent_id"`
	Quantity       int     `json:"quantity"`
	UnitPriceUSD   string  `json:"unit_price_usd"`
	AmountUSD      string  `json:"amount_usd"`
	Currency       string  `json:"currency"`
	TermMonths     int     `json:"term_months"`
	Provider       string  `json:"provider"`
	Status         string  `json:"status"`
	CheckoutURL    string  `json:"checkout_url"`
	ExpiresAt      *string `json:"expires_at"`
	CreatedAt      string  `json:"created_at"`
	PaidAt         *string `json:"paid_at"`
	GrantedAt      *string `json:"granted_at"`
}

type orderEnvelope struct {
	Order orderJSON `json:"order"`
}

func orderView(order payment.Order) orderJSON {
	return orderJSON{
		ID:             order.ID,
		BuyerAccountID: order.BuyerAccountID,
		OwnerAccountID: order.OwnerAccountID,
		AgentID:        order.AgentID,
		Quantity:       order.Quantity,
		UnitPriceUSD:   formatCents(order.UnitPriceCents),
		AmountUSD:      formatCents(order.AmountCents),
		Currency:       order.Currency,
		TermMonths:     order.TermMonths,
		Provider:       order.Provider,
		Status:         order.Status,
		CheckoutURL:    order.CheckoutURL,
		ExpiresAt:      formatTimePointer(order.ExpiresAt),
		CreatedAt:      formatTime(order.CreatedAt),
		PaidAt:         formatTimePointer(order.PaidAt),
		GrantedAt:      formatTimePointer(order.GrantedAt),
	}
}

func formatCents(cents int64) string { return provider.FormatUSD(cents) }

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
