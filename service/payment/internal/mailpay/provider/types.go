// Package provider contains the payment provider port for the mailpay service
// and the two merchant-of-record implementations (Waffo and Creem). A provider
// only creates hosted checkout sessions and verifies/normalizes webhooks; it
// never grants mailbox quota or transitions mailpay orders.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Name identifies a supported payment provider. Alipay is deliberately not
// part of this service.
type Name string

const (
	NameWaffo Name = "waffo"
	NameCreem Name = "creem"
)

// SupportedProviders is the fixed catalog order (Waffo first, then Creem).
var SupportedProviders = []Name{NameWaffo, NameCreem}

// Valid reports whether n is a provider this service supports.
func (n Name) Valid() bool { return n == NameWaffo || n == NameCreem }

// CheckoutRequest is the provider-neutral input for a one-time annual mailbox
// extra-seat purchase. Amounts are always computed by mailpay from integer
// cents; callers cannot influence the charge except through Quantity.
type CheckoutRequest struct {
	OrderID        string
	BuyerAccountID string
	BuyerEmail     string
	OwnerAccountID string
	AgentID        string
	Quantity       int
	AmountCents    int64
	Currency       string
	SuccessURL     string
}

// CheckoutSession is the provider's hosted checkout reference.
type CheckoutSession struct {
	CheckoutURL string
	SessionID   string
	ExpiresAt   *time.Time
}

// WebhookEvent is the verified, provider-neutral representation of a completed
// one-time order. It deliberately contains no buyer email or raw payload so it
// can be stored for reconciliation without logging PII.
type WebhookEvent struct {
	Provider  Name
	EventType string
	EventID   string
	DedupeKey string
	// IdempotencyKey is the mailbox grant idempotency key: "<provider>:<event
	// id>" when the event id is safe, otherwise "<provider>:sha256:<hex>".
	IdempotencyKey    string
	OrderID           string
	OwnerAccountID    string
	AgentID           string
	Quantity          int
	ProviderOrderID   string
	ProviderPaymentID string
	// AmountCents is the actual charged amount in integer cents when the
	// provider event carries it. Both supported providers always include it in
	// their completed-order events; nil means the field was absent.
	AmountCents *int64
	Currency    string
}

// WebhookResult is the outcome of verifying and parsing one webhook request.
type WebhookResult struct {
	OK      bool
	Ignored bool
	Status  int
	Error   string
	Event   WebhookEvent
}

// Provider is implemented by Waffo and Creem.
type Provider interface {
	Name() Name
	CreateCheckout(ctx context.Context, in CheckoutRequest) (CheckoutSession, error)
	ParseWebhook(rawBody []byte, headers http.Header) WebhookResult
}

// ConfigError means a provider is missing required configuration or was given
// an unusable configuration value. Messages only name environment variables and
// never contain secret values.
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

// FormatUSD renders integer cents as a plain USD display string ("4.00").
func FormatUSD(cents int64) string {
	if cents < 0 {
		return "-" + FormatUSD(-cents)
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// parseUSDDisplayCents parses a non-negative USD display amount ("4.00",
// "0.2", "12") into integer cents. More than two decimal places, signs,
// exponents and non-digit characters are rejected.
func parseUSDDisplayCents(raw string) (int64, bool) {
	text := strings.TrimSpace(raw)
	if text == "" || strings.HasPrefix(text, "+") || strings.HasPrefix(text, "-") {
		return 0, false
	}
	whole := text
	frac := ""
	if before, after, ok := strings.Cut(text, "."); ok {
		whole, frac = before, after
		if len(frac) == 0 || len(frac) > 2 {
			return 0, false
		}
	}
	if whole == "" || (len(whole) > 1 && whole[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(whole); i++ {
		if whole[i] < '0' || whole[i] > '9' {
			return 0, false
		}
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return 0, false
		}
	}
	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || wholeValue > math.MaxInt64/100 {
		return 0, false
	}
	fracValue := int64(0)
	switch len(frac) {
	case 1:
		fracValue = int64(frac[0]-'0') * 10
	case 2:
		fracValue = int64(frac[0]-'0')*10 + int64(frac[1]-'0')
	}
	cents := wholeValue*100 + fracValue
	if cents < 0 {
		return 0, false
	}
	return cents, true
}

// safeEventID reports whether an event id can be embedded verbatim in a grant
// idempotency key. The allowed alphabet is deliberately conservative so the
// mailbox service can store the key as an opaque token.
func safeEventID(raw string) bool {
	if raw == "" || len(raw) > 128 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

// IdempotencyKey builds the mailbox grant idempotency key for a provider event
// id. Unsafe or over-long ids are replaced with a deterministic SHA-256 form so
// retries still map to the same key.
func IdempotencyKey(provider Name, eventID string) string {
	if safeEventID(eventID) {
		return string(provider) + ":" + eventID
	}
	sum := sha256.Sum256([]byte(eventID))
	return string(provider) + ":sha256:" + hex.EncodeToString(sum[:])
}

// isLoopbackHost reports whether host is localhost or a loopback IP. Only
// loopback hosts may use plain HTTP, which exists solely for local tests.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateEndpoint validates a configured base URL. Waffo permits plain HTTP
// only for loopback hosts (local tests); Creem always requires HTTPS.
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

// validateSuccessURL requires an absolute https URL (or loopback http for local
// tests). Unlike API base URLs, a success URL may legitimately carry a query
// string such as ?order=mord_..., so validateEndpoint is not used here. Waffo
// documents that its successUrl must be absolute https.
func validateSuccessURL(raw string) error {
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

// parseFlexibleTime parses the timestamp shapes seen in provider responses:
// RFC3339Nano, the millisecond ISO form, and numeric unix seconds/millis.
func parseFlexibleTime(raw string) (time.Time, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02 15:04:05", "2006-01-02"} {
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
