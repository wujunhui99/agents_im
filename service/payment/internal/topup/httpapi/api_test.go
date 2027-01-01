package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
)

type apiRepo struct {
	topups map[string]*store.Topup
	events map[string]string
	getErr error
}

func newAPIRepo() *apiRepo {
	return &apiRepo{topups: map[string]*store.Topup{}, events: map[string]string{}}
}

func (m *apiRepo) InsertTopup(_ context.Context, t *store.Topup) error {
	m.topups[t.ID] = t
	return nil
}
func (m *apiRepo) GetTopup(_ context.Context, id string) (*store.Topup, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	t, ok := m.topups[id]
	if !ok {
		return nil, &store.ErrNotFound{ID: id}
	}
	cp := *t
	return &cp, nil
}
func (m *apiRepo) ClaimEvent(_ context.Context, key, _, _, _ string, _ time.Time) (store.EventClaimState, error) {
	if status, ok := m.events[key]; ok {
		if status == "processed" {
			return store.ClaimAlreadyProcessed, nil
		}
		return store.ClaimInProgress, nil
	}
	m.events[key] = "processing"
	return store.ClaimAcquired, nil
}
func (m *apiRepo) MarkEventProcessed(_ context.Context, key string) error {
	m.events[key] = "processed"
	return nil
}
func (m *apiRepo) ReleaseEventClaim(_ context.Context, key string) error {
	delete(m.events, key)
	return nil
}
func (m *apiRepo) FinishEvent(_ context.Context, key string, final *store.FinalizeTopup) error {
	if final != nil {
		if t, ok := m.topups[final.TopupID]; ok {
			t.Status = store.StatusCompleted
			t.OrderID = final.OrderID
			t.CompletedAt = &final.CompletedAt
		}
	}
	m.events[key] = "processed"
	return nil
}
func (m *apiRepo) ListPendingAlipayTopups(context.Context, int) ([]*store.Topup, error) {
	return nil, nil
}
func (m *apiRepo) Ping(context.Context) error { return nil }
func (m *apiRepo) Close()                     {}

type apiProvider struct {
	name       provider.Name
	currency   string
	topupCalls []provider.CheckoutInput
	verify     func([]byte, http.Header) provider.WebhookResult
}

func (p *apiProvider) Name() provider.Name { return p.name }
func (p *apiProvider) Currency() string    { return p.currency }
func (p *apiProvider) CreateTopupCheckout(_ context.Context, in provider.CheckoutInput) (provider.CheckoutResult, error) {
	p.topupCalls = append(p.topupCalls, in)
	return provider.CheckoutResult{CheckoutURL: "https://" + string(p.name) + ".test/pay/" + in.ID, ExpiresAt: "2026-12-19T12:00:00.000Z", SessionID: "sess_1"}, nil
}
func (p *apiProvider) VerifyAndParseWebhook(raw []byte, headers http.Header) provider.WebhookResult {
	if p.verify != nil {
		return p.verify(raw, headers)
	}
	return provider.WebhookResult{Status: 401, Error: "invalid_signature"}
}

type apiCredit struct{ calls int }

func (c *apiCredit) Grant(context.Context, payment.CreditGrant) error { c.calls++; return nil }

type apiHarness struct {
	handler http.Handler
	repo    *apiRepo
	credit  *apiCredit
	creem   *apiProvider
	alipay  *apiProvider
	now     time.Time
}

func newAPIHarness(t *testing.T) *apiHarness {
	return newAPIHarnessWithProviders(t, nil, provider.NameCreem, provider.NameWaffo, provider.NameAlipay)
}

type apiFormProvider struct {
	*apiProvider
	form string
	err  error
}

func (p *apiFormProvider) BuildTopupPaymentForm(provider.CheckoutInput) (string, error) {
	if p.err != nil {
		return "", p.err
	}
	return p.form, nil
}

func newAPIHarnessWithProviders(t *testing.T, overrides map[provider.Name]provider.Provider, names ...provider.Name) *apiHarness {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "provider"), []byte("creem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy"), []byte("single"), 0o600); err != nil {
		t.Fatal(err)
	}
	creem := &apiProvider{name: provider.NameCreem, currency: "USD"}
	alipay := &apiProvider{name: provider.NameAlipay, currency: "CNY"}
	waffo := &apiProvider{name: provider.NameWaffo, currency: "USD"}
	allProviders := map[provider.Name]provider.Provider{
		provider.NameCreem:  creem,
		provider.NameWaffo:  waffo,
		provider.NameAlipay: alipay,
	}
	for name, p := range overrides {
		allProviders[name] = p
	}
	selectedProviders := map[provider.Name]provider.Provider{}
	for _, name := range names {
		if p, ok := allProviders[name]; ok {
			selectedProviders[name] = p
		}
	}
	router := provider.NewRouter(selectedProviders, dir, "", provider.NameWaffo)
	rate, _ := money.ParseRate("6.70")
	repo := newAPIRepo()
	credit := &apiCredit{}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	svc := payment.NewService(payment.Options{
		Repo: repo, Router: router, Credit: credit, PointsPerUSD: 200, MaxTopupUSD: 500, USDToCNY: rate,
		CheckoutExpiresSeconds: 7200, SuccessURLUAT: "https://uat.agtim.xyz/me/credit",
		SuccessURLProd: "https://agtim.xyz/me/credit", Now: func() time.Time { return now },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	api := New(svc, []string{"https://uat.agtim.xyz"}, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &apiHarness{handler: api.Handler(), repo: repo, credit: credit, creem: creem, alipay: alipay, now: now}
}

func (h *apiHarness) do(t *testing.T, method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func TestHealthAndCheckoutCompatibilityPaths(t *testing.T) {
	h := newAPIHarness(t)
	rec := h.do(t, http.MethodGet, "/payment-api/healthz", "", nil)
	if rec.Code != 200 {
		t.Fatalf("health status = %d body=%s", rec.Code, rec.Body.String())
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["provider"] != "creem" || health["strategy"] != "single" || health["usd_to_cny"] != "6.70" ||
		health["points_per_usd"].(float64) != 200 || health["currency"] != "USD" || health["provider_available"] != true {
		t.Fatalf("health = %+v", health)
	}
	currencies, _ := health["provider_currency"].(map[string]any)
	if currencies["creem"] != "USD" || currencies["waffo"] != "USD" || currencies["alipay"] != "CNY" {
		t.Fatalf("provider_currency = %+v", currencies)
	}

	body := []byte(`{"buyer_identity":"hum_1","buyer_email":"b@example.test","amount_usd":"1.05","environment":"uat"}`)
	rec = h.do(t, http.MethodPost, "/payment-api/api/payments/checkout", "application/json", body)
	if rec.Code != 200 {
		t.Fatalf("checkout status = %d body=%s", rec.Code, rec.Body.String())
	}
	var checkout map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &checkout)
	if checkout["provider"] != "creem" || checkout["currency"] != "USD" || checkout["amount_usd"] != "1.05" ||
		checkout["amount_cny"] != "7.04" || checkout["credit_amount"] != "210" {
		t.Fatalf("checkout = %+v", checkout)
	}
	id := checkout["topup_id"].(string)
	rec = h.do(t, http.MethodGet, "/payment-api/api/payments/topups/"+id, "", nil)
	if rec.Code != 200 {
		t.Fatalf("topup get status = %d body=%s", rec.Code, rec.Body.String())
	}
	var topup map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &topup)
	if topup["id"] != id || topup["buyerIdentity"] != "hum_1" || topup["creditAmount"] != "210" ||
		topup["status"] != "pending" || topup["provider"] != "creem" || topup["amountCny"] != "7.04" {
		t.Fatalf("topup json = %+v", topup)
	}
	if rec := h.do(t, http.MethodPost, "/payment-api/api/payments/checkout", "application/json", []byte(`{"buyer_identity":"hum_1","amount_usd":"1.234"}`)); rec.Code != 400 || !bytes.Contains(rec.Body.Bytes(), []byte(`"reason":"precision"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"min_usd":1`)) {
		t.Fatalf("invalid amount = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookEndpointsAndAlipayPlainTextResponse(t *testing.T) {
	h := newAPIHarness(t)
	event := provider.WebhookEvent{Provider: provider.NameCreem, Type: provider.EventTopupCompleted, DedupeKey: "creem:evt_1", EventID: "evt_1", EventType: "checkout.completed", TopupID: "missing"}
	h.creem.verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Event: event}
	}
	rec := h.do(t, http.MethodPost, "/payment-api/api/payments/webhook/creem", "application/json", []byte(`{}`))
	if rec.Code != 404 || !bytes.Contains(rec.Body.Bytes(), []byte(`topup_not_found`)) {
		t.Fatalf("missing topup webhook = %d %s", rec.Code, rec.Body.String())
	}

	// Alipay must always answer with plain text success/fail (HTTP 200).
	h.alipay.verify = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{Status: 401, Error: "invalid_signature"}
	}
	rec = h.do(t, http.MethodPost, "/payment-api/api/payments/webhook/alipay", "application/x-www-form-urlencoded", []byte("a=b"))
	if rec.Code != 200 || rec.Body.String() != "fail" || rec.Header().Get("Content-Type") == "" {
		t.Fatalf("alipay invalid notify = %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}

	// CORS preflight for the UAT origin.
	req := httptest.NewRequest(http.MethodOptions, "/payment-api/api/payments/checkout", nil)
	req.Header.Set("Origin", "https://uat.agtim.xyz")
	rec = httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "https://uat.agtim.xyz" {
		t.Fatalf("cors preflight = %d headers=%v", rec.Code, rec.Header())
	}
}

func TestTopupStoreFailureIsSurfaced(t *testing.T) {
	h := newAPIHarness(t)
	// Unknown topup id maps to 404 JSON not_found.
	rec := h.do(t, http.MethodGet, "/payment-api/api/payments/topups/missing", "", nil)
	if rec.Code != 404 || !bytes.Contains(rec.Body.Bytes(), []byte(`"error":"not_found"`)) {
		t.Fatalf("not found = %d %s", rec.Code, rec.Body.String())
	}
	var _ = errors.New
}

func TestLegacyCreditSubscriptionCheckoutIsRetired(t *testing.T) {
	h := newAPIHarness(t)
	rec := h.do(t, http.MethodPost, "/payment-api/api/payments/subscription", "application/json",
		[]byte(`{"buyer_identity":"hum_1","buyer_email":"b@example.test","plan":"starter"}`))
	if rec.Code != http.StatusGone {
		t.Fatalf("retired subscription status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"error":"credit_subscription_retired"`)) {
		t.Fatalf("retired subscription body = %s", rec.Body.String())
	}
	if len(h.repo.topups) != 0 {
		t.Fatalf("retired subscription must not create a topup: %+v", h.repo.topups)
	}
	if len(h.creem.topupCalls) != 0 || len(h.alipay.topupCalls) != 0 {
		t.Fatalf("retired subscription must not call a provider checkout")
	}
}

func TestTopupReadyzReflectsDatabaseAndProvider(t *testing.T) {
	h := newAPIHarness(t)
	// No ping wired: readiness must fail visibly instead of pretending ready.
	rec := h.do(t, http.MethodGet, "/payment-api/readyz", "", nil)
	if rec.Code != http.StatusServiceUnavailable || !bytes.Contains(rec.Body.Bytes(), []byte(`"not_ready"`)) {
		t.Fatalf("unwired readiness = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAlipayPayPageErrorsRenderEscapedHTML(t *testing.T) {
	h := newAPIHarness(t)
	h.repo.topups["topup_alipay_pending"] = &store.Topup{
		ID: "topup_alipay_pending", Kind: store.KindTopup, Provider: "alipay", Status: store.StatusPending,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}
	h.repo.topups["topup_alipay_done"] = &store.Topup{
		ID: "topup_alipay_done", Kind: store.KindTopup, Provider: "alipay", Status: store.StatusCompleted,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}
	h.repo.topups["topup_creem"] = &store.Topup{
		ID: "topup_creem", Kind: store.KindTopup, Provider: "creem", Status: store.StatusPending,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}

	cases := []struct {
		name        string
		path        string
		wantStatus  int
		wantMessage string
	}{
		{
			name:        "missing topup legacy path",
			path:        "/payment-api/api/payments/alipay/pay/missing",
			wantStatus:  http.StatusNotFound,
			wantMessage: "payment not found",
		},
		{
			name:        "missing topup new path",
			path:        "/payment-api/c/payment/alipay/pay/missing",
			wantStatus:  http.StatusNotFound,
			wantMessage: "payment not found",
		},
		{
			name:        "non-alipay topup",
			path:        "/payment-api/api/payments/alipay/pay/topup_creem",
			wantStatus:  http.StatusNotFound,
			wantMessage: "payment not found",
		},
		{
			name:        "provider cannot render form",
			path:        "/payment-api/api/payments/alipay/pay/topup_alipay_pending",
			wantStatus:  http.StatusServiceUnavailable,
			wantMessage: "Alipay provider cannot render a payment form",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := h.do(t, http.MethodGet, tc.path, "", nil)
			assertPaymentErrorPage(t, rec, tc.wantStatus, tc.wantMessage)
		})
	}

	rec := h.do(t, http.MethodGet, "/payment-api/api/payments/alipay/pay/topup_alipay_done", "", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Body.String(), "Payment complete") {
		t.Fatalf("completed topup page = %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestAlipayPayPageProviderUnavailableRendersHTML(t *testing.T) {
	h := newAPIHarnessWithProviders(t, nil, provider.NameCreem, provider.NameWaffo)
	h.repo.topups["topup_alipay_1"] = &store.Topup{
		ID: "topup_alipay_1", Kind: store.KindTopup, Provider: "alipay", Status: store.StatusPending,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}
	rec := h.do(t, http.MethodGet, "/payment-api/api/payments/alipay/pay/topup_alipay_1", "", nil)
	assertPaymentErrorPage(t, rec, http.StatusServiceUnavailable, "Alipay provider unavailable")
}

func TestAlipayPayPageFormBuildFailureAndSuccess(t *testing.T) {
	base := &apiProvider{name: provider.NameAlipay, currency: "CNY"}
	formProvider := &apiFormProvider{apiProvider: base, form: "<!doctype html><html><body>alipay form</body></html>"}
	h := newAPIHarnessWithProviders(t, map[provider.Name]provider.Provider{provider.NameAlipay: formProvider}, provider.NameCreem, provider.NameWaffo, provider.NameAlipay)
	h.repo.topups["topup_alipay_1"] = &store.Topup{
		ID: "topup_alipay_1", Kind: store.KindTopup, Provider: "alipay", Status: store.StatusPending,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}

	rec := h.do(t, http.MethodGet, "/payment-api/api/payments/alipay/pay/topup_alipay_1", "", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "alipay form") {
		t.Fatalf("alipay form page = %d %q cache=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"), rec.Body.String())
	}

	formProvider.err = errors.New("signing key failure")
	rec = h.do(t, http.MethodGet, "/payment-api/api/payments/alipay/pay/topup_alipay_1", "", nil)
	assertPaymentErrorPage(t, rec, http.StatusServiceUnavailable, "Alipay payment is unavailable")
	if strings.Contains(rec.Body.String(), "signing key failure") {
		t.Fatalf("internal build error leaked to browser: %s", rec.Body.String())
	}
}

func TestAlipayPayPageStoreFailureReturns503HTML(t *testing.T) {
	h := newAPIHarness(t)
	h.repo.getErr = errors.New("postgres unavailable")
	rec := h.do(t, http.MethodGet, "/payment-api/api/payments/alipay/pay/any", "", nil)
	assertPaymentErrorPage(t, rec, http.StatusServiceUnavailable, "payment service is unavailable")
	if strings.Contains(rec.Body.String(), "postgres") {
		t.Fatalf("store error leaked to browser: %s", rec.Body.String())
	}
}

func TestWritePaymentErrorPageEscapesMessage(t *testing.T) {
	rec := httptest.NewRecorder()
	writePaymentErrorPage(rec, http.StatusBadRequest, `<script>alert("x")</script>`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("error message not escaped: %s", body)
	}
}

func assertPaymentErrorPage(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantMessage string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, wantStatus, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", contentType)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!doctype html>") || !strings.Contains(body, "<p>"+wantMessage+"</p>") {
		t.Fatalf("body = %s, want minimal HTML containing %q", body, wantMessage)
	}
}
