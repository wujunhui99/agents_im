package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mailpayhttp "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/httpapi"
	mailpaypayment "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
	mailpayprovider "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
	subscriptionhttp "github.com/wujunhui99/agents_im/service/payment/internal/subscription/httpapi"
	subprovider "github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
	subscriptionservice "github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
	topuphttp "github.com/wujunhui99/agents_im/service/payment/internal/topup/httpapi"
	topupmoney "github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	topuppayment "github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	topupprovider "github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	topupstore "github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
)

type mailpayStub struct{}

func (mailpayStub) Catalog() mailpaypayment.Catalog {
	return mailpaypayment.Catalog{Currency: "USD", Providers: []mailpaypayment.CatalogProvider{{ID: "waffo", Available: true}}, DefaultProvider: "waffo"}
}
func (mailpayStub) CreateOrder(context.Context, mailpaypayment.CreateOrderInput) (mailpaypayment.Order, error) {
	return mailpaypayment.Order{}, errors.New("unused")
}
func (mailpayStub) GetOrder(context.Context, string) (mailpaypayment.Order, bool, error) {
	return mailpaypayment.Order{}, false, nil
}
func (mailpayStub) ParseWebhook(string, []byte, http.Header) (mailpayprovider.WebhookResult, bool) {
	return mailpayprovider.WebhookResult{OK: true, Ignored: true}, true
}
func (mailpayStub) HandleWebhook(context.Context, mailpayprovider.WebhookEvent) error { return nil }

type subscriptionStub struct{}

func (subscriptionStub) Catalog() subscriptionservice.Catalog {
	return subscriptionservice.Catalog{Currency: "USD", Plans: []subscriptionservice.CatalogPlan{
		{Code: "starter", Available: true}, {Code: "plus", Available: true},
		{Code: "pro", Available: true}, {Code: "max", Available: true},
	}}
}
func (subscriptionStub) CreateCheckout(context.Context, subscriptionservice.CreateCheckoutInput) (subscriptionservice.CheckoutResult, error) {
	return subscriptionservice.CheckoutResult{}, errors.New("unused")
}
func (subscriptionStub) GetSubscription(context.Context, string) (subscriptionservice.Subscription, bool, error) {
	return subscriptionservice.Subscription{}, false, nil
}
func (subscriptionStub) Upgrade(context.Context, string, string) (subscriptionservice.Subscription, error) {
	return subscriptionservice.Subscription{}, errors.New("unused")
}
func (subscriptionStub) Cancel(context.Context, string) (subscriptionservice.Subscription, error) {
	return subscriptionservice.Subscription{}, errors.New("unused")
}
func (subscriptionStub) Resume(context.Context, string) (subscriptionservice.Subscription, error) {
	return subscriptionservice.Subscription{}, errors.New("unused")
}
func (subscriptionStub) Portal(context.Context, string) (string, error) {
	return "", errors.New("unused")
}
func (subscriptionStub) ParseWebhook([]byte, http.Header) subprovider.WebhookResult {
	return subprovider.WebhookResult{OK: true, Ignored: true}
}
func (subscriptionStub) HandleWebhook(context.Context, subprovider.WebhookEvent) error { return nil }

type topupRepo struct {
	pingErr error
	topups  map[string]*topupstore.Topup
}

func newTopupRepo() *topupRepo { return &topupRepo{topups: map[string]*topupstore.Topup{}} }
func (r *topupRepo) InsertTopup(_ context.Context, t *topupstore.Topup) error {
	r.topups[t.ID] = t
	return nil
}
func (r *topupRepo) GetTopup(_ context.Context, id string) (*topupstore.Topup, error) {
	t, ok := r.topups[id]
	if !ok {
		return nil, &topupstore.ErrNotFound{ID: id}
	}
	cp := *t
	return &cp, nil
}
func (r *topupRepo) ClaimEvent(context.Context, string, string, string, string, time.Time) (topupstore.EventClaimState, error) {
	return topupstore.ClaimAcquired, nil
}
func (r *topupRepo) MarkEventProcessed(context.Context, string) error { return nil }
func (r *topupRepo) ReleaseEventClaim(context.Context, string) error  { return nil }
func (r *topupRepo) FinishEvent(context.Context, string, *topupstore.FinalizeTopup) error {
	return nil
}
func (r *topupRepo) ListPendingAlipayTopups(context.Context, int) ([]*topupstore.Topup, error) {
	return nil, nil
}
func (r *topupRepo) Ping(context.Context) error { return r.pingErr }
func (r *topupRepo) Close()                     {}

type topupProvider struct{}

func (topupProvider) Name() topupprovider.Name { return topupprovider.NameCreem }
func (topupProvider) Currency() string         { return "USD" }
func (topupProvider) CreateTopupCheckout(context.Context, topupprovider.CheckoutInput) (topupprovider.CheckoutResult, error) {
	return topupprovider.CheckoutResult{CheckoutURL: "https://checkout.test/1"}, nil
}
func (topupProvider) VerifyAndParseWebhook([]byte, http.Header) topupprovider.WebhookResult {
	return topupprovider.WebhookResult{Status: 401, Error: "invalid_signature"}
}

type topupCredit struct{}

func (topupCredit) Grant(context.Context, topuppayment.CreditGrant) error { return nil }

func newTestServer(t *testing.T, mailpayPing, subscriptionPing, topupPing func(context.Context) error) (http.Handler, *topupRepo) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mailpayAPI := mailpayhttp.New(mailpayStub{}, mailpayPing, mailpayhttp.Options{InternalToken: "mailpay-token", Logger: log.Default()})
	subscriptionAPI := subscriptionhttp.New(subscriptionStub{}, subscriptionPing, subscriptionhttp.Options{InternalToken: "subscription-token"})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "provider"), []byte("creem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy"), []byte("single"), 0o600); err != nil {
		t.Fatal(err)
	}
	router := topupprovider.NewRouter(map[topupprovider.Name]topupprovider.Provider{topupprovider.NameCreem: topupProvider{}}, dir, "", topupprovider.NameWaffo)
	rate, err := topupmoney.ParseRate("6.70")
	if err != nil {
		t.Fatal(err)
	}
	repo := newTopupRepo()
	svc := topuppayment.NewService(topuppayment.Options{
		Repo: repo, Router: router, Credit: topupCredit{},
		PointsPerUSD: 200, MaxTopupUSD: 500, USDToCNY: rate, CheckoutExpiresSeconds: 7200,
		SuccessURLUAT: "https://uat.agtim.xyz/me/credit", SuccessURLProd: "https://agtim.xyz/me/credit",
		Logger: logger,
	})
	topupAPI := topuphttp.New(svc, []string{"https://uat.agtim.xyz"}, "test", logger)
	topupAPI.SetPing(topupPing)
	handler := New(Modules{
		Mailpay: mailpayAPI, Subscription: subscriptionAPI, Topup: topupAPI,
		TopupHealth: func() any { return svc.Health("test") }, Logger: logger,
	}, Options{CORSOrigins: []string{"https://uat.agtim.xyz"}, Logger: logger}).Handler()
	return handler, repo
}

func pingOK(context.Context) error { return nil }

func doRequest(handler http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestComposedRoutesKeepTokensAndPrefixGroupsIsolated(t *testing.T) {
	handler, _ := newTestServer(t, pingOK, pingOK, pingOK)

	// Each internal group only accepts its own module token.
	cases := []struct {
		path   string
		token  string
		status int
	}{
		{"/internal/mailpay/catalog", "subscription-token", http.StatusUnauthorized},
		{"/internal/mailpay/catalog", "mailpay-token", http.StatusOK},
		{"/internal/subscription/catalog", "mailpay-token", http.StatusUnauthorized},
		{"/internal/subscription/catalog", "subscription-token", http.StatusOK},
		{"/internal/catalog", "mailpay-token", http.StatusNotFound},
		{"/internal/catalog", "subscription-token", http.StatusNotFound},
		{"/internal/checkout", "subscription-token", http.StatusNotFound},
		{"/internal/orders", "mailpay-token", http.StatusNotFound},
	}
	for _, tc := range cases {
		rec := doRequest(handler, http.MethodGet, tc.path, tc.token)
		if tc.path == "/internal/orders" || tc.path == "/internal/checkout" {
			rec = doRequestPath(handler, http.MethodPost, tc.path, tc.token)
		}
		if rec.Code != tc.status {
			t.Fatalf("%s with token %q = %d, want %d body=%s", tc.path, tc.token, rec.Code, tc.status, rec.Body.String())
		}
	}

	// Webhook aliases stay on their module: the mailpay/subscription stubs
	// acknowledge verified ignored events, the top-up stub rejects the missing
	// signature with its own 401 envelope.
	if rec := doRequest(handler, http.MethodPost, "/api/mailpay/webhook/creem", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("mailpay webhook alias = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(handler, http.MethodPost, "/api/subscription/webhook/creem", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("subscription webhook alias = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(handler, http.MethodPost, "/api/payments/webhook/creem", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("topup webhook alias = %d %s", rec.Code, rec.Body.String())
	}

	// Retired credit subscription checkout is explicit 410, not a fallback.
	if rec := doRequest(handler, http.MethodPost, "/payment-api/api/payments/subscription", ""); rec.Code != http.StatusGone {
		t.Fatalf("retired topup subscription = %d %s", rec.Code, rec.Body.String())
	}

	// Prefix-tolerant health endpoint.
	if rec := doRequest(handler, http.MethodGet, "/payment-api/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("prefixed healthz = %d", rec.Code)
	}
	rec := doRequest(handler, http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d", rec.Code)
	}
	var healthBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &healthBody); err != nil {
		t.Fatal(err)
	}
	modules, _ := healthBody["modules"].(map[string]any)
	for _, name := range []string{"mailpay", "subscription", "topup"} {
		if _, ok := modules[name]; !ok {
			t.Fatalf("healthz missing module %s: %s", name, rec.Body.String())
		}
	}

	if rec := doRequest(handler, http.MethodGet, "/no-such-route", ""); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Fatalf("unknown route = %d %s", rec.Code, rec.Body.String())
	}
}

func doRequestPath(handler http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestReadyzAggregatesEveryModuleAndIsolatesPerModule(t *testing.T) {
	mailpayErr := error(nil)
	subscriptionErr := error(nil)
	topupErr := error(nil)
	handler, _ := newTestServer(t,
		func(context.Context) error { return mailpayErr },
		func(context.Context) error { return subscriptionErr },
		func(context.Context) error { return topupErr },
	)
	rec := doRequest(handler, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("all-ready = %d %s", rec.Code, rec.Body.String())
	}
	var report struct {
		Status string `json:"status"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range report.Checks {
		seen[c.Name] = true
	}
	for _, name := range []string{"mailpay_postgres", "mailpay_payment_providers", "subscription_postgres", "subscription_subscription_products", "topup_postgres", "topup_payment_provider"} {
		if !seen[name] {
			t.Fatalf("combined readyz missing %s: %s", name, rec.Body.String())
		}
	}

	// One unhealthy module makes the combined readiness fail while the other
	// module-specific readiness endpoints stay ready.
	subscriptionErr = errors.New("postgres down")
	rec = doRequest(handler, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "subscription_postgres") {
		t.Fatalf("combined with subscription down = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(handler, http.MethodGet, "/readyz/subscription", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("subscription readyz = %d", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/readyz/mailpay", ""); rec.Code != http.StatusOK {
		t.Fatalf("mailpay readyz = %d", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/readyz/topup", ""); rec.Code != http.StatusOK {
		t.Fatalf("topup readyz = %d", rec.Code)
	}

	// Top-up database failure is surfaced too.
	subscriptionErr = nil
	topupErr = errors.New("topup db down")
	rec = doRequest(handler, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "topup_postgres") {
		t.Fatalf("combined with topup down = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(handler, http.MethodGet, "/readyz/topup", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("topup readyz = %d", rec.Code)
	}

}
