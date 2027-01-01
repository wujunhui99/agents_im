package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxGrantResponseBody = 1 << 20

// GrantClient is the fulfillment port: it grants extra mailbox seats to a
// human mailbox owner (or a legacy Agent) through the mailbox service's
// internal API.
type GrantClient interface {
	Grant(ctx context.Context, req GrantRequest) error
}

// MailboxClient calls POST {MAILBOX_URL}/internal/grants with an independent
// bearer token. It validates that a 2xx response contains a real grant/quota
// envelope; an empty or malformed 200 is treated as failure, never success.
type MailboxClient struct {
	baseURL string
	token   string
	client  *http.Client
}

// NewMailboxClient builds the mailbox grant client. The bearer token is never
// included in errors or logs.
func NewMailboxClient(baseURL, token string, client *http.Client) (*MailboxClient, error) {
	base := strings.TrimSpace(baseURL)
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("mailbox URL is invalid")
	}
	if parsed.User != nil {
		return nil, errors.New("mailbox URL must not contain credentials")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("mailbox grant token is missing")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &MailboxClient{
		baseURL: strings.TrimRight(base, "/"),
		token:   strings.TrimSpace(token),
		client:  client,
	}, nil
}

// GrantError is a non-success mailbox response. Body text is never included.
type GrantError struct {
	Status int
	Reason string
}

func (e *GrantError) Error() string { return e.Reason }

type mailboxGrantPayload struct {
	OwnerAccountID string `json:"owner_account_id,omitempty"`
	AgentID        string `json:"agent_id,omitempty"`
	Quantity       int    `json:"quantity"`
	Source         string `json:"source"`
	OrderID        string `json:"order_id"`
	OrderLineID    string `json:"order_line_id"`
	BuyerAccountID string `json:"buyer_account_id"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

// Grant implements GrantClient. starts_at/expires_at are sent as UTC RFC3339
// timestamps. Non-2xx responses (including 409 conflicts) are failures; the
// caller keeps the order paid and the event retryable.
func (c *MailboxClient) Grant(ctx context.Context, req GrantRequest) error {
	if (req.OwnerAccountID == "" && req.AgentID == "") || req.OrderID == "" || req.BuyerAccountID == "" || req.IdempotencyKey == "" || req.Quantity <= 0 {
		return errors.New("mailbox grant request is incomplete")
	}
	if req.StartsAt.IsZero() || req.ExpiresAt.IsZero() || !req.ExpiresAt.After(req.StartsAt) {
		return errors.New("mailbox grant period is invalid")
	}
	payload := mailboxGrantPayload{
		OwnerAccountID: req.OwnerAccountID,
		AgentID:        req.AgentID,
		Quantity:       req.Quantity,
		Source:         "mailpay",
		OrderID:        req.OrderID,
		OrderLineID:    "1",
		BuyerAccountID: req.BuyerAccountID,
		StartsAt:       req.StartsAt.UTC().Format(time.RFC3339),
		ExpiresAt:      req.ExpiresAt.UTC().Format(time.RFC3339),
		IdempotencyKey: req.IdempotencyKey,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode mailbox grant request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/internal/grants", bytes.NewReader(encoded))
	if err != nil {
		return errors.New("build mailbox grant request")
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.token)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(httpReq)
	if err != nil {
		return &GrantError{Status: 0, Reason: "mailbox request failed"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxGrantResponseBody))
	if err != nil {
		return &GrantError{Status: resp.StatusCode, Reason: "read mailbox response failed"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusConflict {
			return &GrantError{Status: resp.StatusCode, Reason: "mailbox grant conflict"}
		}
		return &GrantError{Status: resp.StatusCode, Reason: fmt.Sprintf("mailbox grant failed with HTTP %d", resp.StatusCode)}
	}
	// The contract is {"grant":...,"quota":...}. Require a JSON object with at
	// least one of those fields so an empty 2xx or proxy error page cannot mark
	// an order granted.
	var body struct {
		Grant json.RawMessage `json:"grant"`
		Quota json.RawMessage `json:"quota"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return &GrantError{Status: resp.StatusCode, Reason: "mailbox grant response is not valid JSON"}
	}
	grantPresent := len(body.Grant) > 0 && string(body.Grant) != "null"
	quotaPresent := len(body.Quota) > 0 && string(body.Quota) != "null"
	if !grantPresent && !quotaPresent {
		return &GrantError{Status: resp.StatusCode, Reason: "mailbox grant response is missing grant and quota"}
	}
	return nil
}
