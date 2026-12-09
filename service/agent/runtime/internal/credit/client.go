// Package credit is the runtime's client for the existing credit service.
//
// P0 reservation model (see docs/design-docs/agent-runtime-eino.md):
//   - reserve  = POST /credit/spend with biz_type=agent_run, biz_id=<run>:reserve
//   - settle   = POST /admin/credit/grant returning the unused reservation
//   - refund   = the same grant endpoint with the same idempotency key on failure
//   - extra    = a second /credit/spend with biz_id=<run>:extra when usage
//                exceeded the reservation
//
// The credit API does not expose a refund source type yet; refunds are therefore
// recorded as permanent admin grants. This is intentionally visible in the
// ledger and documented as a P0 trade-off.
package credit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client calls the credit HTTP API.
type Client struct {
	baseURL       string
	internalToken string
	adminToken    string
	currency      string
	httpClient    *http.Client
}

// Config configures the client.
type Config struct {
	BaseURL       string
	InternalToken string
	AdminToken    string
	Currency      string
	HTTPClient    *http.Client
}

// New builds a credit client.
func New(cfg Config) (*Client, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("credit: base URL is required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	currency := strings.ToUpper(strings.TrimSpace(cfg.Currency))
	if currency == "" {
		currency = "USD"
	}
	return &Client{
		baseURL:       baseURL,
		internalToken: strings.TrimSpace(cfg.InternalToken),
		adminToken:    strings.TrimSpace(cfg.AdminToken),
		currency:      currency,
		httpClient:    client,
	}, nil
}

// Reserve pre-deducts amount (4-decimal string) from the payer.
func (c *Client) Reserve(ctx context.Context, ownerType, ownerID, runID, amount string) error {
	body := map[string]any{
		"owner_type": ownerType,
		"owner_id":   ownerID,
		"amount":     amount,
		"currency":   c.currency,
		"biz_type":   "agent_run",
		"biz_id":     runID + ":reserve",
		"reason":     "agent runtime reserve",
	}
	return c.post(ctx, "/credit/spend", c.internalToken, "X-Internal-Token", body)
}

// ChargeExtra debits the amount by which actual usage exceeded the reservation.
func (c *Client) ChargeExtra(ctx context.Context, ownerType, ownerID, runID, amount string) error {
	body := map[string]any{
		"owner_type": ownerType,
		"owner_id":   ownerID,
		"amount":     amount,
		"currency":   c.currency,
		"biz_type":   "agent_run",
		"biz_id":     runID + ":extra",
		"reason":     "agent runtime usage overage",
	}
	return c.post(ctx, "/credit/spend", c.internalToken, "X-Internal-Token", body)
}

// Refund returns amount to the payer. The idempotency key is derived from the
// run id, so a settle-refund and a failure-refund can never both apply.
func (c *Client) Refund(ctx context.Context, ownerType, ownerID, runID, amount, reason string) error {
	body := map[string]any{
		"owner_type":      ownerType,
		"owner_id":        ownerID,
		"amount":          amount,
		"currency":        c.currency,
		"grant_kind":      "permanent",
		"reason":          reason,
		"idempotency_key": runID + ":refund",
	}
	return c.post(ctx, "/admin/credit/grant", c.adminToken, "X-Admin-Token", body)
}

func (c *Client) post(ctx context.Context, path, token, header string, body any) error {
	if token == "" {
		return fmt.Errorf("credit: %s credential is not configured", header)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("credit: encode %s: %w", path, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("credit: build %s: %w", path, err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(header, token)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("credit: call %s: %w", path, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("credit: %s returned HTTP %d: %s", path, response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
