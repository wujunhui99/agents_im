package mail

import (
	"context"
	"net/http"
	"strings"
)

// MailpayClient calls the mailpay service's cluster-internal HTTP API.
type MailpayClient struct {
	upstream *upstreamClient
}

func NewMailpayClient(baseURL, token string) *MailpayClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultMailpayURL
	}
	return &MailpayClient{
		upstream: newUpstreamClient(
			baseURL,
			token,
			"mailpay is not configured",
			"mailpay is unavailable",
		),
	}
}

// PlanProvider is one payment provider offered by mailpay.
type PlanProvider struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

// Plans is the public catalog projection. Only these fields are re-encoded, so
// provider credentials or other mailpay internals can never leak to browsers.
type Plans struct {
	UnitPriceUSD    string         `json:"unit_price_usd"`
	MinQuantity     int            `json:"min_quantity"`
	TermMonths      int            `json:"term_months"`
	Currency        string         `json:"currency"`
	Providers       []PlanProvider `json:"providers"`
	DefaultProvider string         `json:"default_provider"`
}

// Order is the browser-visible mailpay order projection. Timestamps and the
// checkout URL are nullable upstream, so they stay pointers and omit when null.
type Order struct {
	ID             string  `json:"id"`
	BuyerAccountID string  `json:"buyer_account_id"`
	AgentID        string  `json:"agent_id"`
	Quantity       int     `json:"quantity"`
	UnitPriceUSD   string  `json:"unit_price_usd"`
	AmountUSD      string  `json:"amount_usd"`
	Currency       string  `json:"currency"`
	TermMonths     int     `json:"term_months"`
	Provider       string  `json:"provider"`
	Status         string  `json:"status"`
	CheckoutURL    *string `json:"checkout_url,omitempty"`
	ExpiresAt      *string `json:"expires_at,omitempty"`
	CreatedAt      *string `json:"created_at,omitempty"`
	PaidAt         *string `json:"paid_at,omitempty"`
	GrantedAt      *string `json:"granted_at,omitempty"`
}

// CreateOrderRequest is built exclusively by the BFF from the authenticated
// human and the verified Agent; no buyer or price field comes from the client.
type CreateOrderRequest struct {
	BuyerAccountID string `json:"buyer_account_id"`
	BuyerEmail     string `json:"buyer_email"`
	AgentID        string `json:"agent_id"`
	Quantity       int    `json:"quantity"`
	Provider       string `json:"provider"`
}

func (c *MailpayClient) Catalog(ctx context.Context) (*Plans, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailpay is not configured")
	}
	var out Plans
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/mailpay/catalog", nil, "", nil, &out, mailpayRequestTimeout); err != nil {
		return nil, err
	}
	if out.Providers == nil {
		out.Providers = []PlanProvider{}
	}
	return &out, nil
}

func (c *MailpayClient) CreateOrder(ctx context.Context, req CreateOrderRequest) (*Order, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailpay is not configured")
	}
	var out struct {
		Order *Order `json:"order"`
	}
	if err := c.upstream.do(ctx, http.MethodPost, "/internal/mailpay/orders", nil, "", req, &out, mailpayOrderTimeout); err != nil {
		return nil, err
	}
	if out.Order == nil {
		return nil, newUpstreamUnavailable(c.upstream.unavailableMessage)
	}
	return out.Order, nil
}

func (c *MailpayClient) GetOrder(ctx context.Context, orderID string) (*Order, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailpay is not configured")
	}
	var out struct {
		Order *Order `json:"order"`
	}
	path := "/internal/mailpay/orders/" + orderID
	if err := c.upstream.do(ctx, http.MethodGet, path, nil, "", nil, &out, mailpayRequestTimeout); err != nil {
		return nil, err
	}
	if out.Order == nil {
		return nil, newUpstreamUnavailable(c.upstream.unavailableMessage)
	}
	return out.Order, nil
}
