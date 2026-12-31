// Package provider wraps the Creem subscription REST API and verifies/normalizes
// Creem webhook events. It never persists subscription state or pushes
// entitlements.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Supported webhook event types. Any other event type is acknowledged (200)
// and ignored.
var KnownEventTypes = map[string]bool{
	"checkout.completed":            true,
	"subscription.active":           true,
	"subscription.paid":             true,
	"subscription.update":           true,
	"subscription.scheduled_cancel": true,
	"subscription.canceled":         true,
	"subscription.expired":          true,
	"subscription.past_due":         true,
	"subscription.unpaid":           true,
	"subscription.paused":           true,
}

// Update behaviors accepted by Creem's subscription upgrade endpoint.
const (
	UpdateBehaviorProrationChargeImmediately = "proration-charge-immediately"
	UpdateBehaviorProrationNone              = "proration-none"
)

// CheckoutRequest is the provider-neutral input for a subscription checkout.
type CheckoutRequest struct {
	SubscriptionID string
	OwnerAccountID string
	OwnerEmail     string
	Plan           string
	ProductID      string
	SuccessURL     string
}

// CheckoutSession is the hosted checkout reference returned by Creem.
type CheckoutSession struct {
	CheckoutURL string
	SessionID   string
	ExpiresAt   *time.Time
}

// SubscriptionSnapshot is the normalized subscription object returned by Creem
// from upgrade/cancel/resume (and embedded in webhooks).
type SubscriptionSnapshot struct {
	ProviderSubscriptionID string
	ProviderCustomerID     string
	ProductID              string
	Plan                   string
	Status                 string
	CurrentPeriodStart     *time.Time
	CurrentPeriodEnd       *time.Time
	CancelAtPeriodEnd      bool
}

// WebhookEvent is the verified, normalized Creem event.
type WebhookEvent struct {
	EventID                string
	EventType              string
	CreatedAt              time.Time
	SubscriptionID         string // internal id from metadata.subscription_id / checkout request_id
	ProviderSubscriptionID string
	ProviderCustomerID     string
	OwnerAccountID         string
	ProductID              string
	Plan                   string // mapped from object.product.id, never metadata.plan
	Status                 string
	CurrentPeriodStart     *time.Time
	CurrentPeriodEnd       *time.Time
	CancelAtPeriodEnd      bool
}

// WebhookResult is the outcome of verifying and parsing a webhook request.
type WebhookResult struct {
	OK      bool
	Ignored bool
	Status  int
	Error   string
	Event   WebhookEvent
}

// Provider is implemented by Creem.
type Provider interface {
	CreateCheckout(ctx context.Context, in CheckoutRequest) (CheckoutSession, error)
	Upgrade(ctx context.Context, providerSubscriptionID, productID, updateBehavior string) (SubscriptionSnapshot, error)
	Cancel(ctx context.Context, providerSubscriptionID string) (SubscriptionSnapshot, error)
	Resume(ctx context.Context, providerSubscriptionID string) (SubscriptionSnapshot, error)
	Portal(ctx context.Context, customerID string) (string, error)
	ParseWebhook(rawBody []byte, headers http.Header) WebhookResult
}

// ConfigError means provider configuration is missing or unusable. Messages
// only name environment variables and never contain secret values.
type ConfigError struct{ Message string }

func (e *ConfigError) Error() string { return e.Message }

func newConfigError(format string, args ...any) *ConfigError {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

// IsConfigError reports whether err is a provider configuration error.
func IsConfigError(err error) bool {
	var target *ConfigError
	return errors.As(err, &target)
}

// asRecord returns v as a JSON object, or nil.
func asRecord(v any) map[string]any {
	record, _ := v.(map[string]any)
	return record
}

// scalarString converts a JSON string or number to a trimmed string.
func scalarString(v any) string {
	switch typed := v.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return strings.TrimSpace(typed.String())
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return ""
	}
}

// headerValue does a case-insensitive header lookup.
func headerValue(headers http.Header, name string) string {
	for key, values := range headers {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

// parseFlexibleTime parses RFC3339/ISO strings and numeric unix seconds/millis.
func parseFlexibleTime(raw string) (time.Time, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z", "2006-01-02T15:04:05Z", "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC(), true
		}
	}
	if number, err := strconv.ParseInt(text, 10, 64); err == nil {
		if number > 1_000_000_000_000 {
			return time.UnixMilli(number).UTC(), true
		}
		return time.Unix(number, 0).UTC(), true
	}
	return time.Time{}, false
}

// parseJSONTime parses a JSON string or number timestamp.
func parseJSONTime(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case string:
		return parseFlexibleTime(typed)
	case json.Number:
		return parseFlexibleTime(typed.String())
	case float64:
		return parseFlexibleTime(strconv.FormatInt(int64(typed), 10))
	default:
		return time.Time{}, false
	}
}

// validateEndpoint validates a configured base URL. Creem API base URLs always
// require https and never carry credentials, query or fragment.
func validateEndpoint(raw string, allowLoopbackHTTP bool) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return nil, errors.New("must be an absolute URL")
	}
	if parsed.User != nil {
		return nil, errors.New("must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("must not contain a query or fragment")
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		if !allowLoopbackHTTP || !isLoopbackHost(parsed.Hostname()) {
			return nil, errors.New("must use https")
		}
	default:
		return nil, errors.New("must use https")
	}
	return parsed, nil
}

// validateReturnURL validates a provider-returned checkout/portal URL. It must
// be an absolute https URL (loopback http is allowed for local tests), may
// carry a query string, and must not contain credentials.
func validateReturnURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("must be an absolute URL")
	}
	if parsed.User != nil {
		return errors.New("must not contain credentials")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()) {
		return nil
	}
	return errors.New("must use https")
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateSuccessURL is validateReturnURL plus requiring no credentials; the
// success URL may have a query string (?checkout=success).
func validateSuccessURL(raw string) error {
	return validateReturnURL(raw)
}

// SafeID makes an opaque id safe for URLs/paths/tokens.
func SafeID(raw string) bool {
	if raw == "" || len(raw) > 200 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == ':' {
			continue
		}
		return false
	}
	return true
}

// hashToken is a small helper for deterministic opaque keys.
func hashToken(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}
