package provider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const creemTestAPIBase = "https://test-api.creem.io"

// CreemOptions constructs a Creem provider. It intentionally only accepts the
// test API (https://test-api.creem.io); the UAT rollout must not move real
// money. A future production rollout must make that decision explicitly.
type CreemOptions struct {
	APIKey           string
	WebhookSecret    string
	ProductID        string
	StarterProductID string
	ProProductID     string
	APIBaseURL       string
	HTTPClient       *http.Client
}

// Creem implements the Creem test REST API + HMAC webhooks, ported from the
// existing Node BFF.
type Creem struct {
	apiKey        string
	webhookSecret string
	productID     string
	starterID     string
	proID         string
	baseURL       string
	client        *http.Client
}

// CreemAPIError is a non-2xx Creem API response.
type CreemAPIError struct {
	Status  int
	Message string
	Code    string
}

func (e *CreemAPIError) Error() string { return e.Message }

func resolveCreemBaseURL(raw string) (string, error) {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	if value == "" {
		value = creemTestAPIBase
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() != "test-api.creem.io" {
		return "", NewConfigError("Creem is restricted to the test API (https://test-api.creem.io); refusing a non-test base URL")
	}
	return value, nil
}

func NewCreem(opts CreemOptions) (*Creem, error) {
	apiKey := strings.TrimSpace(opts.APIKey)
	if apiKey == "" {
		return nil, NewConfigError("CREEM_API_KEY is required for the Creem provider")
	}
	base, err := resolveCreemBaseURL(opts.APIBaseURL)
	if err != nil {
		return nil, err
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &Creem{
		apiKey:        apiKey,
		webhookSecret: strings.TrimSpace(opts.WebhookSecret),
		productID:     strings.TrimSpace(opts.ProductID),
		starterID:     strings.TrimSpace(opts.StarterProductID),
		proID:         strings.TrimSpace(opts.ProProductID),
		baseURL:       base,
		client:        client,
	}, nil
}

func (c *Creem) Name() Name                 { return NameCreem }
func (c *Creem) Currency() string           { return "USD" }
func (c *Creem) SupportsSubscription() bool { return true }

func (c *Creem) CreateTopupCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error) {
	if c.productID == "" {
		return CheckoutResult{}, NewConfigError("CREEM_PRODUCT_ID (one-time template product) is not configured")
	}
	if in.AmountCents < 100 || in.AmountCents > 99_999_999 {
		return CheckoutResult{}, NewConfigError("custom_price must be an integer number of cents between 100 and 99999999")
	}
	body := map[string]any{
		"request_id":   in.ID,
		"product_id":   c.productID,
		"units":        1,
		"custom_price": in.AmountCents,
		"success_url":  in.SuccessURL,
		"metadata":     in.Metadata,
	}
	if in.BuyerEmail != "" {
		body["customer"] = map[string]string{"email": in.BuyerEmail}
	}
	return c.createCheckout(ctx, body)
}

func (c *Creem) CreateSubscriptionCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error) {
	if in.Plan == "" {
		return CheckoutResult{}, NewConfigError("subscription plan is required")
	}
	productID := ""
	switch in.Plan {
	case "starter":
		productID = c.starterID
	case "pro":
		productID = c.proID
	}
	if productID == "" {
		return CheckoutResult{}, NewConfigError("CREEM_SUBSCRIPTION_%s_ID is not configured for plan %s", strings.ToUpper(in.Plan), in.Plan)
	}
	body := map[string]any{
		"request_id":  in.ID,
		"product_id":  productID,
		"units":       1,
		"success_url": in.SuccessURL,
		"metadata":    in.Metadata,
	}
	if in.BuyerEmail != "" {
		body["customer"] = map[string]string{"email": in.BuyerEmail}
	}
	return c.createCheckout(ctx, body)
}

func (c *Creem) createCheckout(ctx context.Context, body map[string]any) (CheckoutResult, error) {
	payload, err := c.post(ctx, "/v1/checkouts", body)
	if err != nil {
		return CheckoutResult{}, err
	}
	var data struct {
		ID          string `json:"id"`
		CheckoutURL string `json:"checkout_url"`
		ExpiresAt   any    `json:"expires_at"`
	}
	if err := json.Unmarshal(payload, &data); err != nil {
		return CheckoutResult{}, fmt.Errorf("creem checkout response is not valid JSON: %w", err)
	}
	checkoutURL := strings.TrimSpace(data.CheckoutURL)
	if checkoutURL == "" {
		return CheckoutResult{}, &CreemAPIError{Status: 502, Message: "Creem checkout response did not include checkout_url"}
	}
	expiresAt := ""
	if text, ok := data.ExpiresAt.(string); ok {
		expiresAt = text
	}
	return CheckoutResult{CheckoutURL: checkoutURL, ExpiresAt: expiresAt, SessionID: strings.TrimSpace(data.ID)}, nil
}

func (c *Creem) post(ctx context.Context, path string, body any) ([]byte, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("creem request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read creem response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := ""
		code := ""
		var parsed map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&parsed) == nil {
			message = creemErrorMessage(parsed["message"])
			if message == "" {
				message = asString(parsed["error"])
			}
			code = asString(parsed["code"])
			if code == "" {
				code = asString(parsed["error_code"])
			}
		}
		if message == "" {
			message = fmt.Sprintf("Creem API request failed with HTTP %d", resp.StatusCode)
		}
		return nil, &CreemAPIError{Status: resp.StatusCode, Message: message, Code: code}
	}
	return raw, nil
}

func creemErrorMessage(raw any) string {
	switch value := raw.(type) {
	case string:
		return strings.TrimSpace(value)
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			if text := asString(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return ""
	}
}

func (c *Creem) VerifyAndParseWebhook(rawBody []byte, headers http.Header) WebhookResult {
	if c.webhookSecret == "" {
		return WebhookResult{Status: 503, Error: "creem_webhook_secret_missing"}
	}
	signature := headerValue(headers, "creem-signature")
	if signature == "" {
		return WebhookResult{Status: 401, Error: "missing_signature"}
	}
	if !creemSignatureMatches(c.webhookSecret, rawBody, signature) {
		return WebhookResult{Status: 401, Error: "invalid_signature"}
	}
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return WebhookResult{Status: 400, Error: "invalid_json"}
	}
	if root == nil {
		return WebhookResult{Status: 400, Error: "invalid_json"}
	}
	eventID := asString(root["id"])
	eventType := asString(root["eventType"])
	if eventID == "" || eventType == "" {
		return WebhookResult{Status: 400, Error: "invalid_event"}
	}
	dedupeKey := "creem:" + eventID

	switch eventType {
	case "checkout.completed":
		object := asRecord(root["object"])
		metadata := asRecord(object["metadata"])
		topupID := asString(metadata["topup_id"])
		if topupID == "" {
			topupID = asString(object["request_id"])
		}
		if topupID == "" {
			return WebhookResult{Status: 400, Error: "missing_topup_id"}
		}
		order := asRecord(object["order"])
		orderID := asString(order["id"])
		paymentID := asString(order["transaction"])
		if paymentID == "" {
			paymentID = orderID
		}
		reasonOrder := orderID
		if reasonOrder == "" {
			reasonOrder = eventID
		}
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameCreem, Type: EventTopupCompleted, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID, TopupID: topupID,
			OrderID: orderID, PaymentID: paymentID, Reason: "creem:" + reasonOrder,
		}}
	case "subscription.paid":
		object := asRecord(root["object"])
		metadata := asRecord(object["metadata"])
		ownerID := asString(metadata["buyer_identity"])
		if ownerID == "" {
			ownerID = asString(metadata["referenceId"])
		}
		points := asString(metadata["credit_amount"])
		if points == "" {
			points = asString(metadata["credits"])
		}
		if ownerID == "" {
			return WebhookResult{Status: 400, Error: "missing_buyer_identity"}
		}
		if !digitsOnly(points) {
			return WebhookResult{Status: 400, Error: "missing_credits"}
		}
		expiresAt := creemSubscriptionPeriodEnd(object)
		if expiresAt == "" {
			return WebhookResult{Status: 400, Error: "missing_current_period_end"}
		}
		objectID := asString(object["id"])
		lastTransaction := asRecord(object["last_transaction"])
		paymentID := asString(object["last_transaction_id"])
		if paymentID == "" {
			paymentID = asString(lastTransaction["id"])
		}
		topupID := asString(metadata["subscription_id"])
		if topupID == "" {
			topupID = asString(metadata["topup_id"])
		}
		environment := NormalizeEnvironment(asString(metadata["environment"]))
		reasonOrder := objectID
		if reasonOrder == "" {
			reasonOrder = eventID
		}
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameCreem, Type: EventSubscriptionGrant, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID, TopupID: topupID,
			OrderID: objectID, PaymentID: paymentID, OwnerID: ownerID, Points: points,
			Environment: environment, ExpiresAt: expiresAt, Reason: "creem-sub:" + reasonOrder,
		}}
	default:
		return WebhookResult{OK: true, Event: WebhookEvent{
			Provider: NameCreem, Type: EventIgnored, DedupeKey: dedupeKey,
			EventType: eventType, EventID: eventID,
		}}
	}
}

func creemSignatureMatches(secret string, rawBody []byte, provided string) bool {
	normalized := strings.ToLower(strings.TrimSpace(provided))
	normalized = strings.TrimPrefix(normalized, "sha256=")
	if len(normalized) != 64 {
		return false
	}
	actual, err := hex.DecodeString(normalized)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(rawBody)
	return hmac.Equal(mac.Sum(nil), actual)
}

func creemSubscriptionPeriodEnd(object map[string]any) string {
	if direct := asString(object["current_period_end_date"]); direct != "" {
		if parsed, ok := parseFlexibleTime(direct); ok {
			return formatISOMillis(parsed)
		}
	}
	transaction := asRecord(object["last_transaction"])
	periodEnd := transaction["period_end"]
	switch value := periodEnd.(type) {
	case json.Number:
		if millis, err := value.Int64(); err == nil {
			return formatISOMillis(time.UnixMilli(millis))
		}
		if millis, err := strconv.ParseFloat(value.String(), 64); err == nil {
			return formatISOMillis(time.UnixMilli(int64(millis)))
		}
	case float64:
		return formatISOMillis(time.UnixMilli(int64(value)))
	case string:
		if parsed, ok := parseFlexibleTime(value); ok {
			return formatISOMillis(parsed)
		}
	}
	return ""
}

// formatISOMillis mirrors JavaScript Date.toISOString() (UTC, millisecond
// precision) used by the Node implementation.
func formatISOMillis(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func parseFlexibleTime(raw string) (time.Time, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z", "2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05", "2006-01-02",
	} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC(), true
		}
	}
	if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
		return time.UnixMilli(millis).UTC(), true
	}
	return time.Time{}, false
}
