package subscriptionbff

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client calls the subscription service's cluster-internal HTTP API.
type Client struct {
	upstream *upstreamClient
}

func NewClient(baseURL, token string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultSubscriptionURL()
	}
	return &Client{
		upstream: newUpstreamClient(
			baseURL,
			token,
			"subscription service is not configured",
			"subscription service is unavailable",
		),
	}
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	input any,
	timeout time.Duration,
) (json.RawMessage, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("subscription service is not configured")
	}
	var raw json.RawMessage
	if err := c.upstream.doJSON(ctx, method, path, query, input, &raw, timeout); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, newUpstreamUnavailable(c.upstream.unavailableMessage)
	}
	return raw, nil
}

// Catalog proxies GET /internal/subscription/catalog unchanged.
func (c *Client) Catalog(ctx context.Context) (json.RawMessage, error) {
	return c.doJSON(ctx, http.MethodGet, "/internal/subscription/catalog", nil, nil, subscriptionRequestTimeout)
}

// GetSubscription returns the raw subscription projection (JSON null when the
// owner has none). A response without the subscription key is invalid.
func (c *Client) GetSubscription(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
	query := url.Values{}
	query.Set("owner_account_id", ownerAccountID)
	raw, err := c.doJSON(ctx, http.MethodGet, "/internal/subscription/subscription", query, nil, subscriptionRequestTimeout)
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	subscription, ok := envelope["subscription"]
	if !ok {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	return subscription, nil
}

// CheckoutRequest is built exclusively by the BFF from the authenticated human
// and the client-chosen plan code; no price or owner field comes from the client.
type CheckoutRequest struct {
	OwnerAccountID string `json:"owner_account_id"`
	OwnerEmail     string `json:"owner_email"`
	Plan           string `json:"plan"`
}

// CreateCheckout validates that the upstream response carries a checkout URL and
// a subscription projection before returning the raw upstream object.
func (c *Client) CreateCheckout(ctx context.Context, req CheckoutRequest) (json.RawMessage, error) {
	raw, err := c.doJSON(ctx, http.MethodPost, "/internal/subscription/checkout", nil, req, subscriptionActionTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Subscription json.RawMessage `json:"subscription"`
		CheckoutURL  string          `json:"checkout_url"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	if strings.TrimSpace(out.CheckoutURL) == "" || len(out.Subscription) == 0 {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	return raw, nil
}

// OwnerActionRequest names the owner and, for plan changes, the target plan.
type OwnerActionRequest struct {
	OwnerAccountID string `json:"owner_account_id"`
	Plan           string `json:"plan,omitempty"`
}

func (c *Client) subscriptionAction(ctx context.Context, path string, req OwnerActionRequest) (json.RawMessage, error) {
	raw, err := c.doJSON(ctx, http.MethodPost, path, nil, req, subscriptionActionTimeout)
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	if _, ok := envelope["subscription"]; !ok {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	return raw, nil
}

func (c *Client) Upgrade(ctx context.Context, ownerAccountID, plan string) (json.RawMessage, error) {
	return c.subscriptionAction(ctx, "/internal/subscription/upgrade", OwnerActionRequest{
		OwnerAccountID: ownerAccountID,
		Plan:           plan,
	})
}

func (c *Client) Cancel(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
	return c.subscriptionAction(ctx, "/internal/subscription/cancel", OwnerActionRequest{OwnerAccountID: ownerAccountID})
}

func (c *Client) Resume(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
	return c.subscriptionAction(ctx, "/internal/subscription/resume", OwnerActionRequest{OwnerAccountID: ownerAccountID})
}

// Portal returns the raw {"url": "..."} portal response after validating that
// the URL is present.
func (c *Client) Portal(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
	raw, err := c.doJSON(ctx, http.MethodPost, "/internal/subscription/portal", nil, OwnerActionRequest{OwnerAccountID: ownerAccountID}, subscriptionActionTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.URL) == "" {
		return nil, newUpstreamUnavailable("subscription service returned an invalid response")
	}
	return raw, nil
}

// Webhook forwards the raw Creem body and signature to the subscription service
// without adding an internal bearer token, returning the upstream status, body
// and content type unchanged.
func (c *Client) Webhook(ctx context.Context, rawBody []byte, signature, contentType string) (int, []byte, string, error) {
	if c == nil {
		return 0, nil, "", newUpstreamUnavailable("subscription service is not configured")
	}
	headers := http.Header{}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/json"
	}
	headers.Set("Content-Type", contentType)
	headers.Set("creem-signature", signature)
	return c.upstream.doRaw(ctx, http.MethodPost, "/webhook/creem", rawBody, headers, subscriptionActionTimeout)
}
