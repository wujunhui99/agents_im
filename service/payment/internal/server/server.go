// Package server composes the three payment modules (mailpay, subscription,
// credit top-up) behind one HTTP listener while keeping their route groups,
// internal tokens and readiness checks isolated.
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/health"
	subscriptionbff "github.com/wujunhui99/agents_im/service/payment/internal/http/subscriptionbff"
	mailpayhttp "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/httpapi"
	subscriptionhttp "github.com/wujunhui99/agents_im/service/payment/internal/subscription/httpapi"
	topuphttp "github.com/wujunhui99/agents_im/service/payment/internal/topup/httpapi"
)

// Modules bundles the module HTTP adapters.
type Modules struct {
	Mailpay      *mailpayhttp.API
	Subscription *subscriptionhttp.API
	Topup        *topuphttp.API
	// SubscriptionBFF is the human-authenticated subscription BFF moved from
	// api-gateway. Its routes live under /c/payment/subscription/*.
	SubscriptionBFF *subscriptionbff.ServiceContext
	// TopupHealth returns the non-secret top-up provider/pricing health view.
	TopupHealth func() any
	Logger      *slog.Logger
}

// Options configures the composed handler.
type Options struct {
	// CORS origins for the browser-facing top-up routes.
	CORSOrigins []string
	Logger      *slog.Logger
}

// Server is the composed payment HTTP handler.
type Server struct {
	modules     Modules
	logger      *slog.Logger
	corsOrigins []string
}

// New builds the HTTP handler. Route groups:
//
//   - /internal/mailpay/*        (mailpay token)
//   - /internal/subscription/*   (subscription token)
//   - /api/payments/*            (top-up browser edge; /payment-api prefix tolerated)
//   - /mailpay/webhook/*, /api/mailpay/webhook/*     (provider signature)
//   - /webhook/creem, /subscription/webhook/creem, /api/subscription/webhook/creem
//   - /c/payment/*               (gateway public paths; /c/payment/subscription/* is the BFF)
//   - /healthz, /readyz, /readyz/{mailpay,subscription,topup}
func New(modules Modules, opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{modules: modules, logger: logger, corsOrigins: opts.CORSOrigins}
}

// Handler returns the root HTTP handler with /payment-api prefix tolerance,
// CORS for the top-up browser routes and panic recovery.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.modules.Mailpay.Register(mux)
	s.modules.Subscription.Register(mux)
	s.modules.Topup.Register(mux)
	s.registerSubscriptionBFF(mux)

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.readiness(""))
	mux.HandleFunc("GET /readyz/mailpay", s.readiness("mailpay"))
	mux.HandleFunc("GET /readyz/subscription", s.readiness("subscription"))
	mux.HandleFunc("GET /readyz/topup", s.readiness("topup"))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]string{"code": "not_found", "message": "not found"},
		})
	})

	handler := topuphttp.StripPaymentAPIPrefix(mux)
	handler = s.corsMiddleware(handler)
	// api-gateway injects X-Agents-* after authenticating; restore those claims
	// for the moved subscription BFF without re-validating a JWT here.
	handler = domainhttp.TrustedIdentity(handler)
	return s.withRecovery(handler)
}

type subscriptionBFFRoute struct {
	pattern string
	handler func(*subscriptionbff.ServiceContext) http.HandlerFunc
}

var subscriptionBFFRoutes = []subscriptionBFFRoute{
	{"GET /c/payment/subscription/plans", subscriptionbff.PlansHandler},
	{"GET /c/payment/subscription", subscriptionbff.GetSubscriptionHandler},
	{"POST /c/payment/subscription/checkout", subscriptionbff.CreateCheckoutHandler},
	{"POST /c/payment/subscription/upgrade", subscriptionbff.UpgradeHandler},
	{"POST /c/payment/subscription/cancel", subscriptionbff.CancelHandler},
	{"POST /c/payment/subscription/resume", subscriptionbff.ResumeHandler},
	{"POST /c/payment/subscription/portal", subscriptionbff.PortalHandler},
}

func (s *Server) registerSubscriptionBFF(mux *http.ServeMux) {
	if s.modules.SubscriptionBFF == nil {
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{
					"code":    "service_unavailable",
					"message": "subscription service is not configured",
				},
			})
		}
		for _, route := range subscriptionBFFRoutes {
			mux.HandleFunc(route.pattern, unavailable)
		}
		return
	}
	for _, route := range subscriptionBFFRoutes {
		mux.HandleFunc(route.pattern, route.handler(s.modules.SubscriptionBFF))
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	modules := map[string]any{
		"mailpay":      map[string]any{"status": "ok", "service": "mailpay"},
		"subscription": map[string]any{"status": "ok", "service": "subscription"},
	}
	if s.modules.TopupHealth != nil {
		modules["topup"] = s.modules.TopupHealth()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"service":   "payment",
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"modules":   modules,
	})
}

func (s *Server) moduleChecks(module string, r *http.Request) []health.Check {
	switch module {
	case "mailpay":
		return s.modules.Mailpay.Checks(r)
	case "subscription":
		return s.modules.Subscription.Checks(r)
	case "topup":
		return s.modules.Topup.Checks(r)
	default:
		return nil
	}
}

func (s *Server) readiness(module string) http.HandlerFunc {
	serviceName := "payment"
	if module != "" {
		serviceName = "payment-" + module
	}
	return health.ReadinessHandler(serviceName, func(r *http.Request) []health.Check {
		if module != "" {
			return s.moduleChecks(module, r)
		}
		// The combined readiness report includes every module's dependencies
		// with a module prefix so a missing provider/plan in one module can
		// never be hidden behind another module's healthy checks.
		var checks []health.Check
		for _, name := range []string{"mailpay", "subscription", "topup"} {
			for _, check := range s.moduleChecks(name, r) {
				check.Name = name + "_" + check.Name
				checks = append(checks, check)
			}
		}
		return checks
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			for _, allowed := range s.corsOrigins {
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

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("payment: recovered panic", "method", r.Method, "path", r.URL.Path)
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"error": map[string]string{"code": "internal_error", "message": "internal server error"},
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
