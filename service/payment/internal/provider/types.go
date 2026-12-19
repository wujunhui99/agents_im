// Package provider contains the payment provider abstraction and the three
// implementations (Creem, Waffo, Alipay) plus the static ConfigMap router.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Name is a merchant-of-record provider identifier.
type Name string

const (
	NameCreem  Name = "creem"
	NameWaffo  Name = "waffo"
	NameAlipay Name = "alipay"
)

// Providers lists every provider the router accepts.
var Providers = []Name{NameCreem, NameWaffo, NameAlipay}

func (n Name) Valid() bool {
	return n == NameCreem || n == NameWaffo || n == NameAlipay
}

// Environment is the browser-visible environment tag (uat | prod). It mirrors
// the existing Node BFF request field (anything other than "uat" is "prod").
type Environment string

const (
	EnvUAT  Environment = "uat"
	EnvProd Environment = "prod"
)

func NormalizeEnvironment(raw string) Environment {
	if raw == "uat" {
		return EnvUAT
	}
	return EnvProd
}

// EventType is the normalized webhook event kind.
type EventType string

const (
	EventTopupCompleted    EventType = "topup.completed"
	EventSubscriptionGrant EventType = "subscription.grant"
	EventIgnored           EventType = "ignored"
)

// CheckoutInput is the provider-neutral checkout request.
type CheckoutInput struct {
	ID               string
	BuyerIdentity    string
	BuyerEmail       string
	Environment      Environment
	SuccessURL       string
	ExpiresInSeconds int
	Metadata         map[string]string
	AmountUSD        string
	AmountCents      int64
	AmountCNY        string
	CNYCents         int64
	Currency         string
	CreditAmount     string
	Plan             string
}

// CheckoutResult is what a provider returns after creating a hosted checkout.
type CheckoutResult struct {
	CheckoutURL string
	ExpiresAt   string
	SessionID   string
}

// WebhookEvent is the provider-neutral normalized event. Provider is never
// inferred from the active router; each webhook endpoint uses its own provider.
type WebhookEvent struct {
	Provider    Name
	Type        EventType
	DedupeKey   string
	EventType   string
	EventID     string
	TopupID     string
	OrderID     string
	PaymentID   string
	OwnerID     string
	Points      string
	Environment Environment
	ExpiresAt   string
	Reason      string
	// AmountCNY is set by Alipay notifications/queries so the service can
	// verify the notified amount against the stored top-up.
	AmountCNY string
	Currency  string
}

// WebhookResult is a verified (or rejected) webhook parse result.
type WebhookResult struct {
	OK     bool
	Status int
	Error  string
	Event  WebhookEvent
}

// Provider is the port every merchant of record implements. A provider never
// grants credit itself; it only creates checkouts and returns normalized
// webhook events.
type Provider interface {
	Name() Name
	Currency() string
	SupportsSubscription() bool
	CreateTopupCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error)
	CreateSubscriptionCheckout(ctx context.Context, in CheckoutInput) (CheckoutResult, error)
	VerifyAndParseWebhook(rawBody []byte, headers http.Header) WebhookResult
}

// ConfigError means the selected provider is missing required configuration.
// The HTTP edge renders it as 503 payment_provider_config_error.
type ConfigError struct{ Message string }

func (e *ConfigError) Error() string { return e.Message }

func NewConfigError(format string, args ...any) *ConfigError {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

// SubscriptionUnsupportedError is returned by Alipay for subscription
// checkout. The HTTP edge renders it as 400 alipay_subscription_unsupported;
// choosing Alipay never silently falls back to another provider.
type SubscriptionUnsupportedError struct{ Message string }

func (e *SubscriptionUnsupportedError) Error() string { return e.Message }

func IsConfigError(err error) bool {
	_, ok := err.(*ConfigError)
	return ok
}

func asRecord(value any) map[string]any {
	record, _ := value.(map[string]any)
	return record
}

func asString(value any) string {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}

func asStringMap(value any) map[string]string {
	record := asRecord(value)
	if record == nil {
		return nil
	}
	out := make(map[string]string, len(record))
	for key, raw := range record {
		if text := asString(raw); text != "" {
			out[key] = text
		}
	}
	return out
}

func headerValue(headers http.Header, name string) string {
	for key, values := range headers {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func digitsOnly(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
