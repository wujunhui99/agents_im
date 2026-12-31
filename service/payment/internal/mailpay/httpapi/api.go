// Package httpapi is the HTTP adapter for mailpay: routing, bearer/internal
// authentication, request size limits, JSON envelopes and status mapping. Order
// rules and fulfillment live in package payment.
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
	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
)

const (
	serviceName          = "mailpay"
	defaultMaxBodyBytes  = int64(1 << 20)
	readinessPingTimeout = 2 * time.Second
)

// Application is the use-case surface consumed by the HTTP adapter.
type Application interface {
	Catalog() payment.Catalog
	CreateOrder(ctx context.Context, in payment.CreateOrderInput) (payment.Order, error)
	GetOrder(ctx context.Context, id string) (payment.Order, bool, error)
	ParseWebhook(providerName string, rawBody []byte, headers http.Header) (provider.WebhookResult, bool)
	HandleWebhook(ctx context.Context, event provider.WebhookEvent) error
}

var _ Application = (*payment.Service)(nil)

// Options configures authentication, limits and test seams for the adapter.
type Options struct {
	InternalToken string
	MaxBodyBytes  int64
	Logger        *log.Logger
}

// API owns the HTTP handler tree and its dependencies.
type API struct {
	app           Application
	ping          func(context.Context) error
	internalToken string
	maxBodyBytes  int64
	logger        *log.Logger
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
	return &API{
		app:           app,
		ping:          ping,
		internalToken: opts.InternalToken,
		maxBodyBytes:  maxBodyBytes,
		logger:        logger,
	}
}

// Register mounts the mailpay routes on a shared mux. Internal routes are
// grouped under /internal/mailpay/ so they cannot collide with the
// subscription module's /internal/subscription/ routes in the merged service.
// Public webhooks accept both the API-prefixed and the Traefik-strip-api
// paths: /api/mailpay/webhook/<provider> and /mailpay/webhook/<provider>.
func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /internal/mailpay/catalog", a.requireInternalToken(a.handleCatalog))
	mux.HandleFunc("POST /internal/mailpay/orders", a.requireInternalToken(a.handleCreateOrder))
	mux.HandleFunc("GET /internal/mailpay/orders/{id}", a.requireInternalToken(a.handleGetOrder))
	for _, prefix := range []string{"/mailpay/webhook", "/api/mailpay/webhook"} {
		mux.HandleFunc("POST "+prefix+"/waffo", a.handleWebhook("waffo"))
		mux.HandleFunc("POST "+prefix+"/creem", a.handleWebhook("creem"))
	}
	// New public gateway paths (deploy/k8s/routes.yaml proxy.payment).
	mux.HandleFunc("POST /c/payment/webhook/mailpay/waffo", a.handleWebhook("waffo"))
	mux.HandleFunc("POST /c/payment/webhook/mailpay/creem", a.handleWebhook("creem"))
}

// Handler returns a complete standalone HTTP handler (used by module tests and
// the legacy single-module mode) including health, auth and panic recovery.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health.LivenessHandler(serviceName))
	mux.HandleFunc("GET /readyz", a.handleReady)
	a.Register(mux)
	mux.HandleFunc("/", a.handleNotFound)
	return a.withRecovery(mux)
}

func (a *API) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusNotFound, "not_found", "not found", "")
}

func (a *API) handleReady(w http.ResponseWriter, r *http.Request) {
	health.ReadinessHandler(serviceName, a.Checks).ServeHTTP(w, r)
}

// Checks returns the mailpay readiness components: database ping and provider
// availability. The merged service aggregates these into the shared /readyz.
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
	for _, p := range catalog.Providers {
		ok := p.Available
		if ok {
			available++
		}
		providerMessage := "unavailable"
		if ok {
			providerMessage = "configured"
		}
		checks = append(checks, health.OptionalComponentCheck("provider_"+p.ID, ok, providerMessage))
	}
	providerMessage := "none configured"
	if available > 0 {
		providerMessage = "at least one configured"
	}
	checks = append(checks, health.ComponentCheck("payment_providers", available > 0, providerMessage))
	return checks
}

func (a *API) handleCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.app.Catalog())
}

func (a *API) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	var input payment.CreateOrderInput
	if !a.decodeJSONBody(w, r, &input) {
		return
	}
	order, err := a.app.CreateOrder(r.Context(), input)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, orderEnvelope{Order: orderView(order)})
}

func (a *API) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	order, ok, err := a.app.GetOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "order_not_found", "order not found", "")
		return
	}
	writeJSON(w, http.StatusOK, orderEnvelope{Order: orderView(order)})
}

func (a *API) handleWebhook(providerName string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, a.maxBodyBytes)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large", "")
				return
			}
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "could not read request body", "")
			return
		}
		result, _ := a.app.ParseWebhook(providerName, raw, r.Header)
		if !result.OK {
			status := result.Status
			if status < 400 || status > 599 {
				status = http.StatusBadRequest
			}
			code := result.Error
			if code == "" {
				code = "webhook_rejected"
			}
			writeAPIError(w, status, code, "webhook rejected", "")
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
}

// decodeJSONBody enforces the body limit, rejects unknown fields (so clients
// cannot send amount/price fields) and requires exactly one JSON object.
func (a *API) decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, a.maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large", "")
			return false
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "request body must be a valid JSON object with no unknown fields", "")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large", "")
			return false
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "request body must contain a single JSON object", "")
		return false
	}
	return true
}

// writeServiceError maps expected payment API errors to their status/code and
// collapses everything else to a generic 500. Unexpected error values are never
// written to logs or responses because DB errors can include row detail (PII).
func (a *API) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *payment.APIError
	if errors.As(err, &apiErr) {
		status := apiErr.Status
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		writeAPIError(w, status, apiErr.Code, apiErr.Message, apiErr.Field)
		return
	}
	a.logger.Printf("mailpay: internal error on %s %s", r.Method, r.URL.Path)
	writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error", "")
}

func (a *API) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				a.logger.Printf("mailpay: recovered panic on %s %s", r.Method, r.URL.Path)
				writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error", "")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
