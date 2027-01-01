package provider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const defaultCreemAPIBaseURL = "https://api.creem.io"

// CreemOptions configures the Creem provider. The base URL may be the
// production API (https://api.creem.io) or the test API
// (https://test-api.creem.io); it must always be https. No test-only
// restriction is applied.
type CreemOptions struct {
	APIKey        string
	WebhookSecret string
	ProductID     string
	APIBaseURL    string
	Env           string // production | test; defaults to production
	HTTPClient    *http.Client
	Now           func() time.Time
}

// Creem implements Creem's one-time checkout REST API and HMAC webhooks.
type Creem struct {
	apiKey        string
	webhookSecret string
	productID     string
	baseURL       string
	env           string
	client        *http.Client
	now           func() time.Time
}

// CreemAPIError is a non-2xx Creem API response. Messages only carry provider
// error text and the HTTP status, never the API key or request body.
type CreemAPIError struct {
	Status  int
	Message string
	Code    string
}

func (e *CreemAPIError) Error() string { return e.Message }

// NewCreem validates the required Creem configuration and builds the provider.
func NewCreem(opts CreemOptions) (*Creem, error) {
	apiKey := strings.TrimSpace(opts.APIKey)
	webhookSecret := strings.TrimSpace(opts.WebhookSecret)
	productID := strings.TrimSpace(opts.ProductID)
	missing := make([]string, 0, 3)
	if apiKey == "" {
		missing = append(missing, "MAILPAY_CREEM_API_KEY")
	}
	if webhookSecret == "" {
		missing = append(missing, "MAILPAY_CREEM_WEBHOOK_SECRET")
	}
	if productID == "" {
		missing = append(missing, "MAILPAY_CREEM_MAIL_PRODUCT_ID")
	}
	if len(missing) > 0 {
		return nil, newConfigError("missing required Creem configuration: %s", strings.Join(missing, ", "))
	}
	env := strings.ToLower(strings.TrimSpace(opts.Env))
	if env == "" {
		env = "production"
	}
	if env != "production" && env != "test" {
		return nil, newConfigError("MAILPAY_CREEM_ENV must be \"production\" or \"test\"")
	}
	base := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if base == "" {
		base = defaultCreemAPIBaseURL
	}
	if _, err := validateEndpoint(base, false); err != nil {
		return nil, newConfigError("MAILPAY_CREEM_API_BASE_URL is invalid: %s", err.Error())
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Creem{
		apiKey:        apiKey,
		webhookSecret: webhookSecret,
		productID:     productID,
		baseURL:       base,
		env:           env,
		client:        client,
		now:           now,
	}, nil
}

// Name implements Provider.
func (c *Creem) Name() Name { return NameCreem }

// Environment returns the configured Creem environment ("production" or
// "test"). It is informational: webhooks are always signature-verified and
// there is no simulated success path.
func (c *Creem) Environment() string { return c.env }

type creemCustomer struct {
	Email string `json:"email"`
}

type creemCheckoutRequest struct {
	RequestID   string            `json:"request_id"`
	ProductID   string            `json:"product_id"`
	Units       int               `json:"units"`
	CustomPrice int64             `json:"custom_price"`
	SuccessURL  string            `json:"success_url"`
	Metadata    map[string]string `json:"metadata"`
	Customer    *creemCustomer    `json:"customer,omitempty"`
}

// CreateCheckout creates a Creem checkout for one unit of a custom-priced
// one-time product. The request_id and metadata carry the mailpay order id.
func (c *Creem) CreateCheckout(ctx context.Context, in CheckoutRequest) (CheckoutSession, error) {
	if in.OrderID == "" || (in.OwnerAccountID == "" && in.AgentID == "") || in.Quantity <= 0 {
		return CheckoutSession{}, errors.New("creem: invalid checkout order input")
	}
	if in.Currency != "USD" {
		return CheckoutSession{}, errors.New("creem: unsupported currency")
	}
	if in.AmountCents <= 0 || in.AmountCents > 99_999_999 {
		return CheckoutSession{}, errors.New("creem: amount is out of range")
	}
	if err := validateSuccessURL(in.SuccessURL); err != nil {
		return CheckoutSession{}, fmt.Errorf("creem: success URL is invalid")
	}
	body := creemCheckoutRequest{
		RequestID:   in.OrderID,
		ProductID:   c.productID,
		Units:       1,
		CustomPrice: in.AmountCents,
		SuccessURL:  in.SuccessURL,
		Metadata: map[string]string{
			"mail_order_id": in.OrderID,
			"quantity":      strconv.Itoa(in.Quantity),
		},
	}
	if in.OwnerAccountID != "" {
		body.Metadata["owner_account_id"] = in.OwnerAccountID
	}
	if in.AgentID != "" {
		body.Metadata["agent_id"] = in.AgentID
	}
	if email := strings.TrimSpace(in.BuyerEmail); email != "" {
		body.Customer = &creemCustomer{Email: email}
	}
	payload, err := c.post(ctx, "/v1/checkouts", body)
	if err != nil {
		return CheckoutSession{}, err
	}
	var data struct {
		ID          string `json:"id"`
		CheckoutURL string `json:"checkout_url"`
		ExpiresAt   any    `json:"expires_at"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response is not valid JSON"}
	}
	checkoutURL := strings.TrimSpace(data.CheckoutURL)
	if checkoutURL == "" {
		return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response did not include checkout_url"}
	}
	if _, err := validateEndpoint(checkoutURL, false); err != nil {
		return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response included an invalid checkout_url"}
	}
	result := CheckoutSession{CheckoutURL: checkoutURL, SessionID: strings.TrimSpace(data.ID)}
	if data.ExpiresAt != nil {
		if text, ok := data.ExpiresAt.(string); ok && strings.TrimSpace(text) == "" {
			data.ExpiresAt = nil
		}
	}
	if data.ExpiresAt != nil {
		parsed, ok := parseJSONTime(data.ExpiresAt)
		if !ok {
			return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response included an invalid expires_at"}
		}
		expires := parsed.UTC()
		result.ExpiresAt = &expires
	}
	return result, nil
}

func (c *Creem) post(ctx context.Context, path string, body any) ([]byte, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode creem request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("creem request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponseBody))
	if err != nil {
		return nil, fmt.Errorf("read creem response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := ""
		code := ""
		var parsed map[string]any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&parsed) == nil {
			message = creemErrorMessage(parsed["message"])
			if message == "" {
				message = creemErrorMessage(parsed["error"])
			}
			code = scalarString(parsed["code"])
			if code == "" {
				code = scalarString(parsed["error_code"])
			}
		}
		if message == "" {
			message = fmt.Sprintf("Creem API request failed with HTTP %d", resp.StatusCode)
		}
		return nil, &CreemAPIError{Status: resp.StatusCode, Message: truncateMessage(message), Code: code}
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
			if text := scalarString(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return ""
	}
}

// ParseWebhook verifies the HMAC-SHA256 creem-signature over the raw body and
// normalizes checkout.completed. The signature may be hex or "sha256=<hex>".
// Other event types are acknowledged and ignored.
func (c *Creem) ParseWebhook(rawBody []byte, headers http.Header) WebhookResult {
	if c.webhookSecret == "" {
		return WebhookResult{Status: http.StatusServiceUnavailable, Error: "creem_webhook_secret_missing"}
	}
	signature := headerValue(headers, "Creem-Signature")
	if signature == "" {
		return WebhookResult{Status: http.StatusUnauthorized, Error: "missing_signature"}
	}
	if !creemSignatureMatches(c.webhookSecret, rawBody, signature) {
		return WebhookResult{Status: http.StatusUnauthorized, Error: "invalid_signature"}
	}
	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil || root == nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_json"}
	}
	eventID := scalarString(root["id"])
	eventType := scalarString(root["eventType"])
	if eventID == "" || eventType == "" || len(eventID) > maxEventIDLength {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	if eventType != "checkout.completed" {
		return WebhookResult{OK: true, Ignored: true, Status: http.StatusOK, Event: WebhookEvent{Provider: NameCreem, EventType: eventType, EventID: eventID}}
	}
	object := asRecord(root["object"])
	if object == nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	if status := scalarString(object["status"]); status != "" && status != "completed" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_checkout_status"}
	}
	metadata := asRecord(object["metadata"])
	orderID := scalarString(metadata["mail_order_id"])
	requestID := scalarString(object["request_id"])
	if orderID != "" && requestID != "" && orderID != requestID {
		return WebhookResult{Status: http.StatusBadRequest, Error: "order_id_mismatch"}
	}
	if orderID == "" {
		orderID = requestID
	}
	if orderID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_order_id"}
	}
	order := asRecord(object["order"])
	if order == nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	if status := scalarString(order["status"]); status != "" && status != "paid" && status != "completed" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_order_status"}
	}

	// Confirm every product reference in the event is the configured mailbox
	// product. checkout.completed carries the product both as object.product and
	// object.order.product.
	productIDs := make([]string, 0, 2)
	if product := object["product"]; product != nil {
		if record := asRecord(product); record != nil {
			if id := scalarString(record["id"]); id != "" {
				productIDs = append(productIDs, id)
			}
		} else if id := scalarString(product); id != "" {
			productIDs = append(productIDs, id)
		}
	}
	if id := scalarString(order["product"]); id != "" {
		productIDs = append(productIDs, id)
	}
	if len(productIDs) == 0 {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_product_id"}
	}
	for _, id := range productIDs {
		if id != c.productID {
			return WebhookResult{Status: http.StatusBadRequest, Error: "product_mismatch"}
		}
	}

	providerOrderID := scalarString(order["id"])
	if providerOrderID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_provider_order_id"}
	}
	paymentID := scalarString(order["transaction"])
	if paymentID == "" {
		paymentID = providerOrderID
	}
	ownerAccountID := scalarString(metadata["owner_account_id"])
	agentID := scalarString(metadata["agent_id"])
	quantity := 0
	if rawQuantity := scalarString(metadata["quantity"]); rawQuantity != "" {
		parsed, err := strconv.Atoi(rawQuantity)
		if err != nil || parsed <= 0 || parsed > 1_000_000 {
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_quantity"}
		}
		quantity = parsed
	}
	currency := strings.ToUpper(scalarString(order["currency"]))
	if currency == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_currency"}
	}
	if currency != "USD" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "unsupported_currency"}
	}
	amountText := scalarString(order["amount"])
	if amountText == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_amount"}
	}
	amountCents, err := strconv.ParseInt(amountText, 10, 64)
	if err != nil || amountCents < 0 {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_amount"}
	}
	return WebhookResult{OK: true, Status: http.StatusOK, Event: WebhookEvent{
		Provider:          NameCreem,
		EventType:         eventType,
		EventID:           eventID,
		DedupeKey:         "creem:checkout.completed:" + eventID,
		IdempotencyKey:    IdempotencyKey(NameCreem, eventID),
		OrderID:           orderID,
		OwnerAccountID:    ownerAccountID,
		AgentID:           agentID,
		Quantity:          quantity,
		ProviderOrderID:   providerOrderID,
		ProviderPaymentID: paymentID,
		AmountCents:       &amountCents,
		Currency:          currency,
	}}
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
