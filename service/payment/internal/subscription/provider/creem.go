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
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
)

const (
	defaultCreemAPIBaseURL = "https://api.creem.io"
	maxProviderResponse    = 1 << 20
	maxEventIDLength       = 200
)

// CreemOptions configures the Creem subscription provider. ProductIDs maps
// fixed plan codes to Creem product ids. APIBaseURL must be https (production
// https://api.creem.io or test https://test-api.creem.io).
type CreemOptions struct {
	APIKey        string
	WebhookSecret string
	ProductIDs    map[string]string // plan code -> product id
	APIBaseURL    string
	Env           string // production | test
	HTTPClient    *http.Client
	Now           func() time.Time
}

// Creem implements Provider for Creem subscriptions.
type Creem struct {
	apiKey        string
	webhookSecret string
	baseURL       string
	env           string
	planByProduct map[string]string
	productByPlan map[string]string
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
	missing := make([]string, 0, 3)
	if apiKey == "" {
		missing = append(missing, "SUBSCRIPTION_CREEM_API_KEY")
	}
	if webhookSecret == "" {
		missing = append(missing, "SUBSCRIPTION_CREEM_WEBHOOK_SECRET")
	}
	if len(missing) > 0 {
		return nil, newConfigError("missing required Creem configuration: %s", strings.Join(missing, ", "))
	}
	productByPlan := make(map[string]string, len(plans.Catalog))
	planByProduct := make(map[string]string, len(plans.Catalog))
	productEnvs := map[string]string{
		plans.CodeStarter: "SUBSCRIPTION_PRODUCT_STARTER",
		plans.CodePlus:    "SUBSCRIPTION_PRODUCT_PLUS",
		plans.CodePro:     "SUBSCRIPTION_PRODUCT_PRO",
		plans.CodeMax:     "SUBSCRIPTION_PRODUCT_MAX",
	}
	missingProducts := make([]string, 0, 4)
	for _, plan := range plans.Catalog {
		productID := strings.TrimSpace(opts.ProductIDs[plan.Code])
		if productID == "" {
			missingProducts = append(missingProducts, productEnvs[plan.Code])
			continue
		}
		if existing, duplicate := planByProduct[productID]; duplicate && existing != plan.Code {
			return nil, newConfigError("%s duplicates another plan product id", productEnvs[plan.Code])
		}
		productByPlan[plan.Code] = productID
		planByProduct[productID] = plan.Code
	}
	if len(missingProducts) > 0 {
		return nil, newConfigError("missing required Creem product configuration: %s", strings.Join(missingProducts, ", "))
	}
	env := strings.ToLower(strings.TrimSpace(opts.Env))
	if env == "" {
		env = "production"
	}
	if env != "production" && env != "test" {
		return nil, newConfigError("SUBSCRIPTION_CREEM_ENV must be \"production\" or \"test\"")
	}
	base := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if base == "" {
		base = defaultCreemAPIBaseURL
	}
	if _, err := validateEndpoint(base, false); err != nil {
		return nil, newConfigError("SUBSCRIPTION_CREEM_API_BASE_URL is invalid: %s", err.Error())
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
		baseURL:       base,
		env:           env,
		planByProduct: planByProduct,
		productByPlan: productByPlan,
		client:        client,
		now:           now,
	}, nil
}

// Environment returns the configured Creem environment ("production" or
// "test"). Webhooks are always signature-verified; there is no simulated path.
func (c *Creem) Environment() string { return c.env }

// ProductForPlan returns the configured product id for a plan code.
func (c *Creem) ProductForPlan(planCode string) string {
	return c.productByPlan[plans.Normalize(planCode)]
}

type creemCustomer struct {
	Email string `json:"email"`
}

type creemCheckoutRequest struct {
	RequestID  string            `json:"request_id"`
	ProductID  string            `json:"product_id"`
	Units      int               `json:"units"`
	SuccessURL string            `json:"success_url"`
	Metadata   map[string]string `json:"metadata"`
	Customer   *creemCustomer    `json:"customer,omitempty"`
}

// CreateCheckout creates a Creem subscription checkout. It never sends
// custom_price: the amount comes from the server-side product/plan mapping.
func (c *Creem) CreateCheckout(ctx context.Context, in CheckoutRequest) (CheckoutSession, error) {
	if strings.TrimSpace(in.SubscriptionID) == "" || strings.TrimSpace(in.OwnerAccountID) == "" {
		return CheckoutSession{}, errors.New("creem: invalid checkout input")
	}
	plan := plans.Normalize(in.Plan)
	productID := strings.TrimSpace(in.ProductID)
	if expected := c.productByPlan[plan]; expected == "" || productID != expected {
		return CheckoutSession{}, errors.New("creem: checkout product is not configured for the plan")
	}
	if err := validateSuccessURL(in.SuccessURL); err != nil {
		return CheckoutSession{}, errors.New("creem: success URL is invalid")
	}
	body := creemCheckoutRequest{
		RequestID:  in.SubscriptionID,
		ProductID:  productID,
		Units:      1,
		SuccessURL: in.SuccessURL,
		Metadata: map[string]string{
			"owner_account_id": in.OwnerAccountID,
			"subscription_id":  in.SubscriptionID,
			"plan":             plan,
		},
	}
	if email := strings.TrimSpace(in.OwnerEmail); email != "" {
		body.Customer = &creemCustomer{Email: email}
	}
	payload, err := c.post(ctx, http.MethodPost, "/v1/checkouts", body)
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
	if err := validateReturnURL(checkoutURL); err != nil {
		return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response included an invalid checkout_url"}
	}
	result := CheckoutSession{CheckoutURL: checkoutURL, SessionID: strings.TrimSpace(data.ID)}
	if data.ExpiresAt != nil {
		if parsed, ok := parseJSONTime(data.ExpiresAt); ok {
			expires := parsed.UTC()
			result.ExpiresAt = &expires
		} else if text := scalarString(data.ExpiresAt); text != "" {
			return CheckoutSession{}, &CreemAPIError{Status: 502, Message: "Creem checkout response included an invalid expires_at"}
		}
	}
	return result, nil
}

// Upgrade changes a subscription's product. updateBehavior must be
// proration-charge-immediately (user upgrade) or proration-none (scheduled
// downgrade application).
func (c *Creem) Upgrade(ctx context.Context, providerSubscriptionID, productID, updateBehavior string) (SubscriptionSnapshot, error) {
	if !SafeID(providerSubscriptionID) {
		return SubscriptionSnapshot{}, errors.New("creem: invalid provider subscription id")
	}
	if !SafeID(productID) {
		return SubscriptionSnapshot{}, errors.New("creem: invalid product id")
	}
	plan, ok := c.planByProduct[productID]
	if !ok {
		return SubscriptionSnapshot{}, errors.New("creem: product id is not configured")
	}
	switch updateBehavior {
	case UpdateBehaviorProrationChargeImmediately, UpdateBehaviorProrationNone:
	default:
		return SubscriptionSnapshot{}, errors.New("creem: invalid update behavior")
	}
	body := struct {
		ProductID      string `json:"product_id"`
		UpdateBehavior string `json:"update_behavior"`
	}{ProductID: productID, UpdateBehavior: updateBehavior}
	payload, err := c.post(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(providerSubscriptionID)+"/upgrade", body)
	if err != nil {
		return SubscriptionSnapshot{}, err
	}
	snapshot, err := c.parseSnapshot(payload, providerSubscriptionID)
	if err != nil {
		return SubscriptionSnapshot{}, err
	}
	if snapshot.ProductID != "" && snapshot.ProductID != productID {
		return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem upgrade response returned an unexpected product"}
	}
	if snapshot.Plan == "" {
		snapshot.Plan = plan
	}
	if snapshot.ProductID == "" {
		snapshot.ProductID = productID
	}
	return snapshot, nil
}

// Cancel schedules cancellation at the end of the current billing period:
// {mode:"scheduled", onExecute:"cancel"}.
func (c *Creem) Cancel(ctx context.Context, providerSubscriptionID string) (SubscriptionSnapshot, error) {
	if !SafeID(providerSubscriptionID) {
		return SubscriptionSnapshot{}, errors.New("creem: invalid provider subscription id")
	}
	body := struct {
		Mode      string `json:"mode"`
		OnExecute string `json:"onExecute"`
	}{Mode: "scheduled", OnExecute: "cancel"}
	payload, err := c.post(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(providerSubscriptionID)+"/cancel", body)
	if err != nil {
		return SubscriptionSnapshot{}, err
	}
	return c.parseSnapshot(payload, providerSubscriptionID)
}

// Resume resumes a subscription whose cancellation was scheduled.
func (c *Creem) Resume(ctx context.Context, providerSubscriptionID string) (SubscriptionSnapshot, error) {
	if !SafeID(providerSubscriptionID) {
		return SubscriptionSnapshot{}, errors.New("creem: invalid provider subscription id")
	}
	payload, err := c.post(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(providerSubscriptionID)+"/resume", struct{}{})
	if err != nil {
		return SubscriptionSnapshot{}, err
	}
	return c.parseSnapshot(payload, providerSubscriptionID)
}

// Portal creates a Creem customer billing portal link.
func (c *Creem) Portal(ctx context.Context, customerID string) (string, error) {
	if !SafeID(customerID) {
		return "", errors.New("creem: invalid customer id")
	}
	body := struct {
		CustomerID string `json:"customer_id"`
	}{CustomerID: customerID}
	payload, err := c.post(ctx, http.MethodPost, "/v1/customers/billing", body)
	if err != nil {
		return "", err
	}
	var data struct {
		URL string `json:"customer_portal_link"`
	}
	if err := json.Unmarshal(payload, &data); err != nil {
		return "", &CreemAPIError{Status: 502, Message: "Creem portal response is not valid JSON"}
	}
	link := strings.TrimSpace(data.URL)
	if link == "" {
		return "", &CreemAPIError{Status: 502, Message: "Creem portal response did not include customer_portal_link"}
	}
	if err := validateReturnURL(link); err != nil {
		return "", &CreemAPIError{Status: 502, Message: "Creem portal response included an invalid customer_portal_link"}
	}
	return link, nil
}

// parseSnapshot parses a Creem subscription object for upgrade/cancel/resume.
func (c *Creem) parseSnapshot(payload []byte, fallbackID string) (SubscriptionSnapshot, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil || root == nil {
		return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem subscription response is not valid JSON"}
	}
	// Accept either a bare subscription object or {"object":...}/{"subscription":...}.
	object := root
	if inner := asRecord(root["object"]); inner != nil {
		if _, hasID := inner["id"]; hasID {
			object = inner
		} else if _, hasProduct := inner["product"]; hasProduct {
			object = inner
		}
	} else if inner := asRecord(root["subscription"]); inner != nil {
		object = inner
	}
	return c.snapshotFromObject(object, fallbackID)
}

func (c *Creem) snapshotFromObject(object map[string]any, fallbackID string) (SubscriptionSnapshot, error) {
	if object == nil {
		return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem subscription response is missing object"}
	}
	id := scalarString(object["id"])
	if id == "" {
		id = fallbackID
	}
	if id == "" {
		return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem subscription response is missing id"}
	}
	snapshot := SubscriptionSnapshot{
		ProviderSubscriptionID: id,
		Status:                 scalarString(object["status"]),
	}
	if customerID := nestedID(object["customer"]); customerID != "" {
		snapshot.ProviderCustomerID = customerID
	}
	productValue := object["product"]
	productID := nestedID(productValue)
	if productID == "" {
		if record := asRecord(productValue); record != nil {
			productID = scalarString(record["id"])
			if productID == "" {
				productID = scalarString(record["product_id"])
			}
		}
	}
	if productID != "" {
		plan, known := c.planByProduct[productID]
		if !known {
			return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem response returned an unconfigured product"}
		}
		snapshot.ProductID = productID
		snapshot.Plan = plan
	}
	if raw, present := object["current_period_start_date"]; present && raw != nil {
		if parsed, ok := parseJSONTime(raw); ok {
			start := parsed.UTC()
			snapshot.CurrentPeriodStart = &start
		} else if scalarString(raw) != "" {
			return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem response included an invalid current_period_start_date"}
		}
	}
	if raw, present := object["current_period_end_date"]; present && raw != nil {
		if parsed, ok := parseJSONTime(raw); ok {
			end := parsed.UTC()
			snapshot.CurrentPeriodEnd = &end
		} else if scalarString(raw) != "" {
			return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem response included an invalid current_period_end_date"}
		}
	}
	if flag, ok := object["cancel_at_period_end"].(bool); ok {
		snapshot.CancelAtPeriodEnd = flag
	}
	if snapshot.CurrentPeriodStart != nil && snapshot.CurrentPeriodEnd != nil && !snapshot.CurrentPeriodEnd.After(*snapshot.CurrentPeriodStart) {
		return SubscriptionSnapshot{}, &CreemAPIError{Status: 502, Message: "Creem response included an invalid billing period"}
	}
	return snapshot, nil
}

func nestedID(value any) string {
	if record := asRecord(value); record != nil {
		if id := scalarString(record["id"]); id != "" {
			return id
		}
		return ""
	}
	return scalarString(value)
}

func (c *Creem) post(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode creem request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponse))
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

func truncateMessage(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 300 {
		return message[:300]
	}
	return message
}

// ParseWebhook verifies the HMAC-SHA256 creem-signature over the raw body and
// normalizes supported subscription events. Unknown event types are
// acknowledged and ignored. Signature may be hex or "sha256=<hex>".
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
	if eventType == "" {
		eventType = scalarString(root["event_type"])
	}
	if eventID == "" || eventType == "" || len(eventID) > maxEventIDLength {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	if !KnownEventTypes[eventType] {
		return WebhookResult{OK: true, Ignored: true, Status: http.StatusOK, Event: WebhookEvent{EventID: eventID, EventType: eventType}}
	}
	createdAtValue, hasCreatedAt := root["created_at"]
	createdAt, ok := parseJSONTime(createdAtValue)
	if !hasCreatedAt || !ok {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event_created_at"}
	}
	object := asRecord(root["object"])
	if object == nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	metadata := asRecord(object["metadata"])
	ownerAccountID := scalarString(metadata["owner_account_id"])
	if ownerAccountID == "" || !strings.HasPrefix(ownerAccountID, "hum_") || !SafeID(ownerAccountID) {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_owner_metadata"}
	}
	metadataSubID := scalarString(metadata["subscription_id"])
	if metadataSubID != "" && !strings.HasPrefix(metadataSubID, "ssub_") {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_subscription_metadata"}
	}

	event := WebhookEvent{
		EventID:        eventID,
		EventType:      eventType,
		CreatedAt:      createdAt,
		OwnerAccountID: ownerAccountID,
		SubscriptionID: metadataSubID,
		Status:         scalarString(object["status"]),
	}

	productID := nestedID(object["product"])
	if productID == "" {
		if record := asRecord(object["product"]); record != nil {
			productID = scalarString(record["id"])
			if productID == "" {
				productID = scalarString(record["product_id"])
			}
		}
	}
	if productID != "" {
		plan, known := c.planByProduct[productID]
		if !known {
			return WebhookResult{Status: http.StatusBadRequest, Error: "product_mismatch"}
		}
		event.ProductID = productID
		event.Plan = plan
	}

	if eventType == "checkout.completed" {
		requestID := scalarString(object["request_id"])
		if requestID != "" && !strings.HasPrefix(requestID, "ssub_") {
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_request_id"}
		}
		if requestID != "" && metadataSubID != "" && requestID != metadataSubID {
			return WebhookResult{Status: http.StatusBadRequest, Error: "subscription_id_mismatch"}
		}
		if requestID != "" {
			event.SubscriptionID = requestID
		}
		if event.SubscriptionID == "" {
			return WebhookResult{Status: http.StatusBadRequest, Error: "missing_subscription_id"}
		}
		if productID == "" {
			return WebhookResult{Status: http.StatusBadRequest, Error: "missing_product_id"}
		}
		event.ProviderSubscriptionID = nestedID(object["subscription"])
		if event.ProviderSubscriptionID == "" {
			if record := asRecord(object["subscription"]); record != nil {
				event.ProviderSubscriptionID = scalarString(record["id"])
			}
		}
		event.ProviderCustomerID = nestedID(object["customer"])
		if event.ProviderCustomerID == "" {
			if record := asRecord(object["customer"]); record != nil {
				event.ProviderCustomerID = scalarString(record["id"])
			}
		}
		return WebhookResult{OK: true, Status: http.StatusOK, Event: event}
	}

	// subscription.* events
	providerSubID := scalarString(object["id"])
	if providerSubID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_provider_subscription_id"}
	}
	event.ProviderSubscriptionID = providerSubID
	if customerID := nestedID(object["customer"]); customerID != "" {
		event.ProviderCustomerID = customerID
	}
	if productID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_product_id"}
	}
	if raw, present := object["current_period_start_date"]; present && raw != nil {
		if parsed, ok := parseJSONTime(raw); ok {
			start := parsed.UTC()
			event.CurrentPeriodStart = &start
		} else if scalarString(raw) != "" {
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_period"}
		}
	}
	if raw, present := object["current_period_end_date"]; present && raw != nil {
		if parsed, ok := parseJSONTime(raw); ok {
			end := parsed.UTC()
			event.CurrentPeriodEnd = &end
		} else if scalarString(raw) != "" {
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_period"}
		}
	}
	if event.CurrentPeriodStart != nil && event.CurrentPeriodEnd != nil && !event.CurrentPeriodEnd.After(*event.CurrentPeriodStart) {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_period"}
	}
	if flag, ok := object["cancel_at_period_end"].(bool); ok {
		event.CancelAtPeriodEnd = flag
	}
	if eventType == "subscription.active" || eventType == "subscription.paid" {
		if event.CurrentPeriodEnd == nil {
			return WebhookResult{Status: http.StatusBadRequest, Error: "missing_period_end"}
		}
	}
	return WebhookResult{OK: true, Status: http.StatusOK, Event: event}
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
