package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// MailPlanProvider is one payment provider entry in the mail quota plan catalog.
type MailPlanProvider struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

// MailPlans is the browser-safe mailpay catalog projection.
type MailPlans struct {
	UnitPriceUSD    string             `json:"unit_price_usd"`
	MinQuantity     int                `json:"min_quantity"`
	TermMonths      int                `json:"term_months"`
	Currency        string             `json:"currency"`
	Providers       []MailPlanProvider `json:"providers"`
	DefaultProvider string             `json:"default_provider"`
}

// MailOrder is the safe read-only projection of one mailpay order. Buyer
// identity and the payment checkout URL are intentionally omitted: an Agent
// may inspect its own quota order status but must never receive a payment
// approval link or never create/pay an order through MCP.
type MailOrder struct {
	ID           string  `json:"id"`
	AgentID      string  `json:"agent_id"`
	Quantity     int     `json:"quantity"`
	UnitPriceUSD string  `json:"unit_price_usd"`
	AmountUSD    string  `json:"amount_usd"`
	Currency     string  `json:"currency"`
	TermMonths   int     `json:"term_months"`
	Provider     string  `json:"provider"`
	Status       string  `json:"status"`
	ExpiresAt    *string `json:"expires_at,omitempty"`
	CreatedAt    string  `json:"created_at,omitempty"`
	PaidAt       *string `json:"paid_at,omitempty"`
	GrantedAt    *string `json:"granted_at,omitempty"`
}

// MailBillingBackend exposes the safe read-only mail billing capabilities.
// subjectID is the token subject: an agt_ Agent id for Agent tokens or a hum_
// human public id for human mail tokens; actAccountID is the hum_ acting human
// carried by an Agent OAuth token (empty otherwise).
type MailBillingBackend interface {
	GetMailPlans(ctx context.Context) (*MailPlans, error)
	GetMailOrder(ctx context.Context, orderID, subjectID, actAccountID string) (*MailOrder, error)
}

type mailpayOrderPayload struct {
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
	CheckoutURL    string  `json:"checkout_url"`
	ExpiresAt      *string `json:"expires_at"`
	CreatedAt      string  `json:"created_at"`
	PaidAt         *string `json:"paid_at"`
	GrantedAt      *string `json:"granted_at"`
}

type mailpayClient struct {
	baseURL string
	token   string
	timeout time.Duration
	http    *http.Client
}

type billingMailBackend struct {
	MailBackend
	client *mailpayClient
}

// WithMailBilling wraps an existing mail backend with the read-only mailpay
// billing surface. A missing base URL/token leaves the wrapper unconfigured so
// the billing tools fail closed while mailbox tools keep working.
func WithMailBilling(base MailBackend, baseURL, token string, timeout time.Duration) MailBackend {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if baseURL == "" || token == "" {
		return base
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &billingMailBackend{
		MailBackend: base,
		client: &mailpayClient{
			baseURL: baseURL,
			token:   token,
			timeout: timeout,
			http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}},
		},
	}
}

func (b *billingMailBackend) GetMailPlans(ctx context.Context) (*MailPlans, error) {
	if b == nil || b.client == nil {
		return nil, apperror.Internal("mail billing backend is not configured")
	}
	var out MailPlans
	if err := b.client.do(ctx, http.MethodGet, "/internal/mailpay/catalog", &out); err != nil {
		return nil, err
	}
	if out.Providers == nil {
		out.Providers = []MailPlanProvider{}
	}
	return &out, nil
}

func (b *billingMailBackend) GetMailOrder(ctx context.Context, orderID, subjectID, actAccountID string) (*MailOrder, error) {
	if b == nil || b.client == nil {
		return nil, apperror.Internal("mail billing backend is not configured")
	}
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return nil, apperror.InvalidArgumentField("order_id is required", "order_id")
	}
	var out struct {
		Order *mailpayOrderPayload `json:"order"`
	}
	if err := b.client.do(ctx, http.MethodGet, "/internal/mailpay/orders/"+url.PathEscape(orderID), &out); err != nil {
		return nil, err
	}
	order := out.Order
	if order == nil {
		return nil, apperror.ServiceUnavailable("mailpay returned no order")
	}
	subject := strings.TrimSpace(subjectID)
	if subject == "" {
		return nil, apperror.NotFound("order not found")
	}
	buyer := strings.TrimSpace(order.BuyerAccountID)
	orderAgent := strings.TrimSpace(order.AgentID)
	if strings.HasPrefix(subject, "hum_") {
		// Human mail token: the human is the buyer directly.
		if buyer != subject {
			return nil, apperror.NotFound("order not found")
		}
	} else if strings.HasPrefix(subject, "agt_") {
		if orderAgent == "" || strings.HasPrefix(orderAgent, "hum_") {
			// Owner-targeted order (no legacy Agent binding): only the acting
			// human owner may see it.
			act := strings.TrimSpace(actAccountID)
			if act == "" || buyer != act {
				return nil, apperror.NotFound("order not found")
			}
		} else {
			// Legacy Agent-targeted order keeps the existing agent + act checks.
			if orderAgent != subject {
				return nil, apperror.NotFound("order not found")
			}
			if act := strings.TrimSpace(actAccountID); act != "" && buyer != act {
				return nil, apperror.NotFound("order not found")
			}
		}
	} else {
		return nil, apperror.NotFound("order not found")
	}
	return &MailOrder{
		ID:           order.ID,
		AgentID:      order.AgentID,
		Quantity:     order.Quantity,
		UnitPriceUSD: order.UnitPriceUSD,
		AmountUSD:    order.AmountUSD,
		Currency:     order.Currency,
		TermMonths:   order.TermMonths,
		Provider:     order.Provider,
		Status:       order.Status,
		ExpiresAt:    order.ExpiresAt,
		CreatedAt:    order.CreatedAt,
		PaidAt:       order.PaidAt,
		GrantedAt:    order.GrantedAt,
	}, nil
}

func (c *mailpayClient) do(ctx context.Context, method, path string, output any) error {
	if c == nil || c.baseURL == "" || c.token == "" {
		return apperror.Internal("mail billing backend is not configured")
	}
	endpoint, err := url.Parse(c.baseURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return apperror.ServiceUnavailable("mailpay is unavailable")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint.String(), nil)
	if err != nil {
		return apperror.ServiceUnavailable("mailpay is unavailable")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return apperror.ServiceUnavailable("mailpay is unavailable")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return apperror.ServiceUnavailable("mailpay is unavailable")
	}
	if resp.StatusCode == http.StatusNotFound {
		return apperror.NotFound("order not found")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apperror.ServiceUnavailable("mailpay is unavailable")
	}
	if err := json.Unmarshal(raw, output); err != nil {
		return apperror.ServiceUnavailable("mailpay returned an invalid response")
	}
	return nil
}
