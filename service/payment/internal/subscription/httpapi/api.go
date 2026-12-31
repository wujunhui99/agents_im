// Package httpapi is the HTTP adapter for the subscription service: routing,
// bearer/internal authentication, request size limits, JSON envelopes and
// status mapping. Business rules live in package subscription.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
)

const (
	serviceName          = "subscription"
	defaultMaxBodyBytes  = int64(1 << 20)
	readinessPingTimeout = 2 * time.Second
)

// Application is the use-case surface consumed by the HTTP adapter.
type Application interface {
	Catalog() subscription.Catalog
	CreateCheckout(ctx context.Context, in subscription.CreateCheckoutInput) (subscription.CheckoutResult, error)
	GetSubscription(ctx context.Context, ownerAccountID string) (subscription.Subscription, bool, error)
	Upgrade(ctx context.Context, ownerAccountID, plan string) (subscription.Subscription, error)
	Cancel(ctx context.Context, ownerAccountID string) (subscription.Subscription, error)
	Resume(ctx context.Context, ownerAccountID string) (subscription.Subscription, error)
	Portal(ctx context.Context, ownerAccountID string) (string, error)
	ParseWebhook(rawBody []byte, headers http.Header) provider.WebhookResult
	HandleWebhook(ctx context.Context, event provider.WebhookEvent) error
}

var _ Application = (*subscription.Service)(nil)

// Options configures authentication, limits and test seams for the adapter.
type Options struct {
	InternalToken string
	MaxBodyBytes  int64
	Logger        *log.Logger
	Now           func() time.Time
}

// API owns the HTTP handler tree and its dependencies.
type API struct {
	app           Application
	ping          func(context.Context) error
	internalToken string
	maxBodyBytes  int64
	logger        *log.Logger
	now           func() time.Time
}

// New builds the HTTP adapter. A non-positive body limit falls back to 1 MiB.
func New(app Application, ping func(context.Context) error, opts Options) *API {
	maxBodyBytes := opts.MaxBodyBytes
	if maxBodyBytes <= 0 {
		maxBodyBytes = defaultMaxBodyBytes
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &API{
		app:           app,
		ping:          ping,
		internalToken: opts.InternalToken,
		maxBodyBytes:  maxBodyBytes,
		logger:        logger,
		now:           now,
	}
}

// Register mounts the subscription routes on a shared mux. Internal routes are
// grouped under /internal/subscription/ so they cannot collide with the
// mailpay module's /internal/mailpay/ routes in the merged service. The Creem
// webhook keeps every previously registered external path.
func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /internal/subscription/catalog", a.requireInternalToken(a.handleCatalog))
	mux.HandleFunc("POST /internal/subscription/checkout", a.requireInternalToken(a.handleCreateCheckout))
	mux.HandleFunc("GET /internal/subscription/subscription", a.requireInternalToken(a.handleGetSubscription))
	mux.HandleFunc("POST /internal/subscription/upgrade", a.requireInternalToken(a.handleUpgrade))
	mux.HandleFunc("POST /internal/subscription/cancel", a.requireInternalToken(a.handleCancel))
	mux.HandleFunc("POST /internal/subscription/resume", a.requireInternalToken(a.handleResume))
	mux.HandleFunc("POST /internal/subscription/portal", a.requireInternalToken(a.handlePortal))
	for _, path := range []string{"/webhook/creem", "/subscription/webhook/creem", "/api/subscription/webhook/creem", "/c/payment/webhook/subscription/creem"} {
		mux.HandleFunc("POST "+path, a.handleWebhook)
	}
}

// Handler returns a complete standalone HTTP handler (used by module tests)
// including health, auth and panic recovery.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health.LivenessHandler(serviceName))
	mux.HandleFunc("GET /readyz", a.handleReady)
	a.Register(mux)
	mux.HandleFunc("/", a.handleNotFound)
	return a.withRecovery(mux)
}

func (a *API) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusNotFound, "not_found", "not found")
}

func (a *API) handleReady(w http.ResponseWriter, r *http.Request) {
	health.ReadinessHandler(serviceName, a.Checks).ServeHTTP(w, r)
}

// Checks returns the subscription readiness components: database ping and all
// four plan products configured. The merged service aggregates these into the
// shared /readyz.
func (a *API) Checks(r *http.Request) []health.Check {
	ctx, cancel := context.WithTimeout(r.Context(), readinessPingTimeout)
	defer cancel()
	err := errors.New("database ping is not configured")
	if a.ping != nil {
		err = a.ping(ctx)
	}
	message := "ping ok"
	if err != nil {
		message = "ping failed"
	}
	checks := []health.Check{health.ComponentCheck("postgres", err == nil, message)}

	catalog := a.app.Catalog()
	available := 0
	for _, plan := range catalog.Plans {
		if plan.Available {
			available++
		}
	}
	planMessage := "unavailable"
	if available > 0 {
		planMessage = "configured"
	}
	checks = append(checks, health.ComponentCheck("subscription_products", available == len(catalog.Plans) && available > 0, planMessage))
	return checks
}

func (a *API) handleCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.app.Catalog())
}

type checkoutEnvelope struct {
	Subscription subscription.Projection `json:"subscription"`
	CheckoutURL  string                  `json:"checkout_url"`
}

type subscriptionEnvelope struct {
	Subscription subscription.Projection `json:"subscription"`
}

type nullableSubscriptionEnvelope struct {
	Subscription *subscription.Projection `json:"subscription"`
}

func (a *API) handleCreateCheckout(w http.ResponseWriter, r *http.Request) {
	var input subscription.CreateCheckoutInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	result, err := a.app.CreateCheckout(r.Context(), input)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, checkoutEnvelope{
		Subscription: subscription.Project(result.Subscription, a.now()),
		CheckoutURL:  result.CheckoutURL,
	})
}

func (a *API) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	owner := r.URL.Query().Get("owner_account_id")
	sub, ok, err := a.app.GetSubscription(r.Context(), owner)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, nullableSubscriptionEnvelope{Subscription: nil})
		return
	}
	projection := subscription.Project(sub, a.now())
	writeJSON(w, http.StatusOK, nullableSubscriptionEnvelope{Subscription: &projection})
}

func (a *API) handleUpgrade(w http.ResponseWriter, r *http.Request) {
	var input subscription.UpgradeInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	sub, err := a.app.Upgrade(r.Context(), input.OwnerAccountID, input.Plan)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, subscriptionEnvelope{Subscription: subscription.Project(sub, a.now())})
}

func (a *API) handleCancel(w http.ResponseWriter, r *http.Request) {
	var input subscription.OwnerInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	sub, err := a.app.Cancel(r.Context(), input.OwnerAccountID)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, subscriptionEnvelope{Subscription: subscription.Project(sub, a.now())})
}

func (a *API) handleResume(w http.ResponseWriter, r *http.Request) {
	var input subscription.OwnerInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	sub, err := a.app.Resume(r.Context(), input.OwnerAccountID)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, subscriptionEnvelope{Subscription: subscription.Project(sub, a.now())})
}

func (a *API) handlePortal(w http.ResponseWriter, r *http.Request) {
	var input subscription.OwnerInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	link, err := a.app.Portal(r.Context(), input.OwnerAccountID)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link})
}

func (a *API) handleWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, a.maxBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "could not read request body")
		return
	}
	result := a.app.ParseWebhook(raw, r.Header)
	if !result.OK {
		status := result.Status
		if status < 400 || status > 599 {
			status = http.StatusBadRequest
		}
		code := result.Error
		if code == "" {
			code = "webhook_rejected"
		}
		writeAPIError(w, status, code, "webhook rejected")
		return
	}
	if result.Ignored {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": true})
		return
	}
	if err := a.app.HandleWebhook(r.Context(), result.Event); err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// decodeJSONBody enforces the body limit, rejects unknown fields (so clients
// cannot send amounts, prices or provider ids) and requires exactly one JSON
// object.
func (a *API) decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, a.maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large")
			return false
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "request body must be a valid JSON object with no unknown fields")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large")
			return false
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "request body must contain a single JSON object")
		return false
	}
	return true
}

// writeServiceError maps expected API errors to their status/code and collapses
// everything else to a generic 500. Unexpected error values are never written to
// logs or responses because DB errors can include row detail (PII).
func (a *API) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *subscription.APIError
	if errors.As(err, &apiErr) {
		status := apiErr.Status
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		writeAPIError(w, status, apiErr.Code, apiErr.Message)
		return
	}
	a.logger.Printf("subscription: internal error on %s %s", r.Method, r.URL.Path)
	writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error")
}

func (a *API) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				a.logger.Printf("subscription: recovered panic on %s %s", r.Method, r.URL.Path)
				writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
