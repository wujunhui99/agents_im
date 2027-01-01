// Package httpapi is the public HTTP edge of the Go payment BFF. Browser
// traffic and MoR webhooks hit these routes; internal callers use gRPC.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
)

const maxBodyBytes = 1 << 20

// API serves the HTTP routes.
type API struct {
	svc         *payment.Service
	corsOrigins []string
	logger      *slog.Logger
	webhookEnv  string
	ping        func(context.Context) error
}

func New(svc *payment.Service, corsOrigins []string, webhookEnv string, logger *slog.Logger) *API {
	if logger == nil {
		logger = slog.Default()
	}
	return &API{svc: svc, corsOrigins: corsOrigins, logger: logger, webhookEnv: webhookEnv}
}

// SetPing wires the top-up store database ping used by readiness checks.
func (a *API) SetPing(ping func(context.Context) error) {
	a.ping = ping
}

// Register mounts the top-up browser/webhook routes on a shared mux. The old
// credit-subscription checkout endpoint is intentionally retired and returns
// an explicit 410 instead of creating any provider checkout.
func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/payments/checkout", a.handleCheckout)
	mux.HandleFunc("POST /api/payments/subscription", a.handleRetiredSubscription)
	mux.HandleFunc("GET /api/payments/topups/{id}", a.handleGetTopup)
	mux.HandleFunc("POST /api/payments/topups/{id}/sync", a.handleSyncTopup)
	mux.HandleFunc("POST /api/payments/webhook", a.webhookHandler(provider.NameWaffo))
	mux.HandleFunc("POST /api/payments/webhook/waffo", a.webhookHandler(provider.NameWaffo))
	mux.HandleFunc("POST /api/payments/webhook/creem", a.webhookHandler(provider.NameCreem))
	mux.HandleFunc("POST /api/payments/webhook/alipay", a.webhookHandler(provider.NameAlipay))
	mux.HandleFunc("GET /api/payments/alipay/pay/{id}", a.handleAlipayPayPage)
	mux.HandleFunc("GET /payment/success", a.handleSuccessPage)

	// New public gateway paths (deploy/k8s/routes.yaml proxy.payment). Body and
	// response semantics are identical to the legacy /api/payments routes.
	mux.HandleFunc("POST /c/payment/topups", a.handleCheckout)
	mux.HandleFunc("GET /c/payment/topups/{topup_id}", a.handleGetTopup)
	mux.HandleFunc("POST /c/payment/topups/{topup_id}/sync", a.handleSyncTopup)
	mux.HandleFunc("GET /c/payment/alipay/pay/{topup_id}", a.handleAlipayPayPage)
	mux.HandleFunc("POST /c/payment/webhook/topup/waffo", a.webhookHandler(provider.NameWaffo))
	mux.HandleFunc("POST /c/payment/webhook/topup/creem", a.webhookHandler(provider.NameCreem))
	mux.HandleFunc("POST /c/payment/webhook/topup/alipay", a.webhookHandler(provider.NameAlipay))
}

// Handler returns the standalone HTTP handler. It accepts both the externally
// visible /payment-api-prefixed paths and the stripped paths the ingress
// forwards (Traefik strips /payment-api before the request reaches the service).
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.handleHealth)
	mux.HandleFunc("GET /readyz", a.handleReady)
	a.Register(mux)
	withCORS := a.corsMiddleware(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Be tolerant of both prefix-present and prefix-stripped paths.
		if r.URL.Path == "/payment-api" || strings.HasPrefix(r.URL.Path, "/payment-api/") {
			clone := r.Clone(r.Context())
			clone.URL.Path = strings.TrimPrefix(r.URL.Path, "/payment-api")
			if clone.URL.Path == "" {
				clone.URL.Path = "/"
			}
			r = clone
		}
		withCORS.ServeHTTP(w, r)
	})
}

// StripPaymentAPIPrefix tolerates both /payment-api-prefixed and stripped
// paths. The merged server applies this once for every module.
func StripPaymentAPIPrefix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/payment-api" || strings.HasPrefix(r.URL.Path, "/payment-api/") {
			clone := r.Clone(r.Context())
			clone.URL.Path = strings.TrimPrefix(r.URL.Path, "/payment-api")
			if clone.URL.Path == "" {
				clone.URL.Path = "/"
			}
			r = clone
		}
		next.ServeHTTP(w, r)
	})
}

// CORSMiddleware applies the top-up browser CORS policy. The merged server
// wraps its whole handler with it.
func (a *API) CORSMiddleware(next http.Handler) http.Handler {
	return a.corsMiddleware(next)
}

func (a *API) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			for _, allowed := range a.corsOrigins {
				if origin == allowed {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Add("Vary", "Origin")
					break
				}
			}
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

type errorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
	Reason  string `json:"reason,omitempty"`
	MinUSD  *int64 `json:"min_usd,omitempty"`
	MaxUSD  *int64 `json:"max_usd,omitempty"`
}

func writeServiceError(w http.ResponseWriter, svcErr *payment.Error) {
	if svcErr == nil {
		return
	}
	body := errorResponse{Error: svcErr.Code, Message: svcErr.Message, Reason: svcErr.Reason}
	if svcErr.Code == "invalid_amount_usd" {
		min := svcErr.MinUSD
		max := svcErr.MaxUSD
		body.MinUSD = &min
		body.MaxUSD = &max
	}
	writeJSON(w, svcErr.Status, body)
}

func decodeBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return nil, false
	}
	if body == nil {
		body = map[string]any{}
	}
	return body, true
}

func bodyString(body map[string]any, key string) string {
	value, ok := body[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

func (a *API) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.svc.Health(a.webhookEnv))
}

func (a *API) handleReady(w http.ResponseWriter, r *http.Request) {
	health.ReadinessHandler("payment-topup", a.Checks).ServeHTTP(w, r)
}

// Checks returns the top-up readiness components: database ping and the active
// provider router state. The merged service aggregates these into /readyz.
func (a *API) Checks(r *http.Request) []health.Check {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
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

	info := a.svc.Health(a.webhookEnv)
	providerMessage := "configured"
	if info.RouterError != "" {
		providerMessage = "router config invalid"
	} else if !info.ProviderAvailable {
		providerMessage = "selected provider unavailable"
	}
	checks = append(checks, health.ComponentCheck("payment_provider", info.RouterError == "" && info.ProviderAvailable, providerMessage))
	return checks
}

func (a *API) handleRetiredSubscription(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{
		"error":   "credit_subscription_retired",
		"message": "legacy credit subscriptions are retired; use the entitlement subscription API",
	})
}

func (a *API) handleCheckout(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeBody(w, r)
	if !ok {
		return
	}
	resp, svcErr := a.svc.CreateCheckout(r.Context(), payment.CheckoutRequest{
		BuyerIdentity: bodyString(body, "buyer_identity"),
		BuyerEmail:    bodyString(body, "buyer_email"),
		Environment:   bodyString(body, "environment"),
		Origin:        r.Header.Get("Origin"),
		AmountUSD:     body["amount_usd"],
		CreditAmount:  body["credit_amount"],
	})
	if svcErr != nil {
		if svcErr.Status >= 500 {
			a.logger.Error("payment checkout failed", "code", svcErr.Code, "message", svcErr.Message)
		}
		writeServiceError(w, svcErr)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// TopupJSON mirrors the legacy Topup JSON shape (camelCase) plus the new
// currency fields, so the existing web client and old top-up lookups work.
type TopupJSON struct {
	ID                string            `json:"id"`
	Kind              string            `json:"kind"`
	Plan              string            `json:"plan,omitempty"`
	BuyerIdentity     string            `json:"buyerIdentity"`
	BuyerEmail        string            `json:"buyerEmail"`
	AmountUSD         string            `json:"amountUsd"`
	AmountCNY         string            `json:"amountCny,omitempty"`
	Currency          string            `json:"currency,omitempty"`
	CreditAmount      string            `json:"creditAmount"`
	Environment       string            `json:"environment"`
	Status            string            `json:"status"`
	CheckoutURL       string            `json:"checkoutUrl,omitempty"`
	ExpiresAt         string            `json:"expiresAt,omitempty"`
	OrderID           string            `json:"orderId,omitempty"`
	PaymentID         string            `json:"paymentId,omitempty"`
	CreatedAt         string            `json:"createdAt"`
	CompletedAt       string            `json:"completedAt,omitempty"`
	Provider          string            `json:"provider,omitempty"`
	ProviderSessionID string            `json:"providerSessionId,omitempty"`
	ProviderMetadata  map[string]string `json:"providerMetadata,omitempty"`
}

func formatMillis(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func topupJSON(t *store.Topup) TopupJSON {
	out := TopupJSON{
		ID: t.ID, Kind: t.Kind, Plan: t.Plan, BuyerIdentity: t.BuyerIdentity, BuyerEmail: t.BuyerEmail,
		AmountUSD: t.AmountUSD, AmountCNY: t.AmountCNY, Currency: t.Currency,
		CreditAmount: fmt.Sprintf("%d", t.CreditAmount), Environment: t.Environment, Status: t.Status,
		CheckoutURL: t.CheckoutURL, OrderID: t.OrderID, PaymentID: t.PaymentID,
		CreatedAt: formatMillis(t.CreatedAt), Provider: t.Provider,
		ProviderSessionID: t.ProviderSessionID, ProviderMetadata: t.ProviderMetadata,
	}
	if t.ExpiresAt != nil {
		out.ExpiresAt = formatMillis(*t.ExpiresAt)
	}
	if t.CompletedAt != nil {
		out.CompletedAt = formatMillis(*t.CompletedAt)
	}
	return out
}

func (a *API) handleGetTopup(w http.ResponseWriter, r *http.Request) {
	topup, svcErr := a.svc.GetTopup(r.Context(), topupPathID(r))
	if svcErr != nil {
		writeServiceError(w, svcErr)
		return
	}
	writeJSON(w, http.StatusOK, topupJSON(topup))
}

func (a *API) handleSyncTopup(w http.ResponseWriter, r *http.Request) {
	topup, svcErr := a.svc.SyncAlipayTopup(r.Context(), topupPathID(r))
	if svcErr != nil {
		writeServiceError(w, svcErr)
		return
	}
	writeJSON(w, http.StatusOK, topupJSON(topup))
}

func (a *API) webhookHandler(name provider.Name) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			if name == provider.NameAlipay {
				writeAlipayText(w, "fail")
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		result := a.svc.HandleWebhook(r.Context(), name, raw, r.Header)
		if name == provider.NameAlipay {
			if result.Status == http.StatusOK {
				writeAlipayText(w, "success")
			} else {
				a.logger.Warn("alipay webhook rejected", "error", result.Error)
				writeAlipayText(w, "fail")
			}
			return
		}
		if result.Status == http.StatusOK {
			w.WriteHeader(http.StatusOK)
			return
		}
		if result.Status >= 500 {
			a.logger.Warn("payment webhook unavailable", "provider", string(name), "error", result.Error)
		}
		writeJSON(w, result.Status, map[string]string{"error": result.Error})
	}
}

func writeAlipayText(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, text)
}

func (a *API) handleAlipayPayPage(w http.ResponseWriter, r *http.Request) {
	topup, svcErr := a.svc.GetTopup(r.Context(), topupPathID(r))
	if svcErr != nil {
		status := svcErr.Status
		if status < http.StatusBadRequest || status > 599 {
			status = http.StatusInternalServerError
		}
		message := "payment request failed"
		switch {
		case status == http.StatusNotFound:
			message = "payment not found"
		case status >= http.StatusInternalServerError:
			message = "payment service is unavailable"
		}
		writePaymentErrorPage(w, status, message)
		return
	}
	if topup.Provider != string(provider.NameAlipay) {
		writePaymentErrorPage(w, http.StatusNotFound, "payment not found")
		return
	}
	if topup.Status == store.StatusCompleted {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><body><h1>Payment complete</h1><p>You can return to Agents IM.</p></body></html>")
		return
	}
	p, ok := a.svc.Provider(provider.NameAlipay)
	if !ok {
		writePaymentErrorPage(w, http.StatusServiceUnavailable, "Alipay provider unavailable")
		return
	}
	formProvider, ok := p.(provider.PaymentFormProvider)
	if !ok {
		writePaymentErrorPage(w, http.StatusServiceUnavailable, "Alipay provider cannot render a payment form")
		return
	}
	form, err := formProvider.BuildTopupPaymentForm(provider.CheckoutInput{
		ID: topup.ID, BuyerIdentity: topup.BuyerIdentity, BuyerEmail: topup.BuyerEmail,
		Environment: provider.Environment(topup.Environment), AmountUSD: topup.AmountUSD,
		AmountCNY: topup.AmountCNY, Currency: topup.Currency,
		CreditAmount: fmt.Sprintf("%d", topup.CreditAmount), ExpiresInSeconds: 0,
	})
	if err != nil {
		a.logger.Error("payment alipay form build failed", "error", err)
		writePaymentErrorPage(w, http.StatusServiceUnavailable, "Alipay payment is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, form)
}

// writePaymentErrorPage renders a minimal escaped HTML error page for the
// browser-facing Alipay pay page. It keeps errors human-readable in a
// navigation context instead of leaking a bare text/plain body.
func writePaymentErrorPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Payment error</title></head><body><h1>Payment error</h1><p>"+html.EscapeString(message)+"</p></body></html>")
}

// topupPathID reads the top-up id parameter from either the legacy {id}
// patterns or the new /c/payment {topup_id} routes.
func topupPathID(r *http.Request) string {
	if id := r.PathValue("id"); id != "" {
		return id
	}
	return r.PathValue("topup_id")
}

func (a *API) handleSuccessPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, "<h1>Payment complete</h1><p>You can return to Agents IM.</p>")
}
