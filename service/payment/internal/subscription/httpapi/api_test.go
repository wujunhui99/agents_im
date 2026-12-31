package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/plans"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
)

const testToken = "internal-secret-token"

var testNowValue = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

type stubApp struct {
	catalog      subscription.Catalog
	createFn     func(context.Context, subscription.CreateCheckoutInput) (subscription.CheckoutResult, error)
	getFn        func(context.Context, string) (subscription.Subscription, bool, error)
	upgradeFn    func(context.Context, string, string) (subscription.Subscription, error)
	cancelFn     func(context.Context, string) (subscription.Subscription, error)
	resumeFn     func(context.Context, string) (subscription.Subscription, error)
	portalFn     func(context.Context, string) (string, error)
	parseFn      func([]byte, http.Header) provider.WebhookResult
	handleFn     func(context.Context, provider.WebhookEvent) error
	createInputs []subscription.CreateCheckoutInput
	parseBodies  [][]byte
	parseHeaders []http.Header
	handled      []provider.WebhookEvent
	panicCatalog bool
}

func defaultCatalog() subscription.Catalog {
	catalog := subscription.Catalog{Currency: "USD"}
	for _, plan := range plans.Catalog {
		catalog.Plans = append(catalog.Plans, subscription.CatalogPlan{
			Code: plan.Code, Name: plan.Name, PriceUSD: plans.FormatUSD(plan.PriceCents),
			PriceCents: plan.PriceCents, Agents: plan.AgentSeats, Mailboxes: plan.MailboxSeats, Available: true,
		})
	}
	return catalog
}

func defaultSubscription() subscription.Subscription {
	start := testNowValue.AddDate(0, 0, -5)
	end := testNowValue.AddDate(0, 1, -5)
	return subscription.Subscription{
		ID:                     "ssub_0123456789abcdef0123456789abcdef",
		OwnerAccountID:         "hum_owner_1",
		Plan:                   "plus",
		Status:                 subscription.StatusActive,
		Provider:               "creem",
		ProviderSubscriptionID: "crem_sub_1",
		CurrentPeriodStart:     &start,
		CurrentPeriodEnd:       &end,
		CreatedAt:              testNowValue.Add(-time.Hour),
		UpdatedAt:              testNowValue.Add(-time.Minute),
	}
}

func newStubApp() *stubApp {
	return &stubApp{catalog: defaultCatalog()}
}

func (a *stubApp) Catalog() subscription.Catalog {
	if a.panicCatalog {
		panic("secret panic value")
	}
	return a.catalog
}

func (a *stubApp) CreateCheckout(_ context.Context, in subscription.CreateCheckoutInput) (subscription.CheckoutResult, error) {
	a.createInputs = append(a.createInputs, in)
	if a.createFn != nil {
		return a.createFn(context.Background(), in)
	}
	sub := defaultSubscription()
	sub.Status = subscription.StatusPending
	sub.CheckoutURL = "https://checkout.creem.test/1"
	return subscription.CheckoutResult{Subscription: sub, CheckoutURL: sub.CheckoutURL}, nil
}

func (a *stubApp) GetSubscription(_ context.Context, owner string) (subscription.Subscription, bool, error) {
	if a.getFn != nil {
		return a.getFn(context.Background(), owner)
	}
	if owner != "hum_owner_1" {
		return subscription.Subscription{}, false, nil
	}
	return defaultSubscription(), true, nil
}

func (a *stubApp) Upgrade(_ context.Context, owner, plan string) (subscription.Subscription, error) {
	if a.upgradeFn != nil {
		return a.upgradeFn(context.Background(), owner, plan)
	}
	sub := defaultSubscription()
	sub.Plan = plan
	return sub, nil
}

func (a *stubApp) Cancel(_ context.Context, owner string) (subscription.Subscription, error) {
	if a.cancelFn != nil {
		return a.cancelFn(context.Background(), owner)
	}
	sub := defaultSubscription()
	sub.Status = subscription.StatusScheduledCancel
	sub.CancelAtPeriodEnd = true
	return sub, nil
}

func (a *stubApp) Resume(_ context.Context, owner string) (subscription.Subscription, error) {
	if a.resumeFn != nil {
		return a.resumeFn(context.Background(), owner)
	}
	return defaultSubscription(), nil
}

func (a *stubApp) Portal(_ context.Context, owner string) (string, error) {
	if a.portalFn != nil {
		return a.portalFn(context.Background(), owner)
	}
	return "https://portal.creem.test/cus_1", nil
}

func (a *stubApp) ParseWebhook(raw []byte, headers http.Header) provider.WebhookResult {
	a.parseBodies = append(a.parseBodies, append([]byte(nil), raw...))
	a.parseHeaders = append(a.parseHeaders, headers.Clone())
	if a.parseFn != nil {
		return a.parseFn(raw, headers)
	}
	return provider.WebhookResult{OK: true, Status: http.StatusOK, Event: provider.WebhookEvent{EventID: "evt_1", EventType: "subscription.paid"}}
}

func (a *stubApp) HandleWebhook(_ context.Context, event provider.WebhookEvent) error {
	a.handled = append(a.handled, event)
	if a.handleFn != nil {
		return a.handleFn(context.Background(), event)
	}
	return nil
}

func newTestAPI(t *testing.T, app Application, ping func(context.Context) error) http.Handler {
	t.Helper()
	return New(app, ping, Options{
		InternalToken: testToken,
		Logger:        log.New(io.Discard, "", 0),
		Now:           func() time.Time { return testNowValue },
	}).Handler()
}

func doRequest(t *testing.T, handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func decodeJSON(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(recorder.Body.String()))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
	return body
}

func wantErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d body=%s", recorder.Code, status, recorder.Body.String())
	}
	body := decodeJSON(t, recorder)
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", recorder.Body.String())
	}
	if errObj["code"] != code {
		t.Fatalf("error code = %v, want %s", errObj["code"], code)
	}
	if _, ok := errObj["message"].(string); !ok {
		t.Fatalf("error message missing: %s", recorder.Body.String())
	}
}

func TestAuthAndHealth(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(t, app, func(context.Context) error { return nil })

	// health endpoints need no auth
	rec := doRequest(t, handler, http.MethodGet, "/healthz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodGet, "/readyz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz status = %d body=%s", rec.Code, rec.Body.String())
	}
	// readyz fails when database ping fails
	failing := New(app, func(context.Context) error { return errors.New("down") }, Options{InternalToken: testToken, Logger: log.New(io.Discard, "", 0)}).Handler()
	rec = doRequest(t, failing, http.MethodGet, "/readyz", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz with failing ping = %d", rec.Code)
	}

	// internal routes require the bearer token
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/internal/subscription/catalog", ""},
		{http.MethodPost, "/internal/subscription/checkout", `{}`},
		{http.MethodGet, "/internal/subscription/subscription?owner_account_id=hum_owner_1", ""},
		{http.MethodPost, "/internal/subscription/upgrade", `{}`},
		{http.MethodPost, "/internal/subscription/cancel", `{}`},
		{http.MethodPost, "/internal/subscription/resume", `{}`},
		{http.MethodPost, "/internal/subscription/portal", `{}`},
	} {
		rec := doRequest(t, handler, tc.method, tc.path, tc.body, "")
		wantErrorEnvelope(t, rec, http.StatusUnauthorized, "unauthorized")
		rec = doRequest(t, handler, tc.method, tc.path, tc.body, "wrong-token")
		wantErrorEnvelope(t, rec, http.StatusUnauthorized, "unauthorized")
	}
	rec = doRequest(t, handler, http.MethodGet, "/does-not-exist", "", "")
	wantErrorEnvelope(t, rec, http.StatusNotFound, "not_found")
}

func TestCatalogContract(t *testing.T) {
	handler := newTestAPI(t, newStubApp(), func(context.Context) error { return nil })
	rec := doRequest(t, handler, http.MethodGet, "/internal/subscription/catalog", "", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog status = %d", rec.Code)
	}
	body := decodeJSON(t, rec)
	if body["currency"] != "USD" {
		t.Fatalf("catalog currency = %v", body["currency"])
	}
	planList, ok := body["plans"].([]any)
	if !ok || len(planList) != 4 {
		t.Fatalf("plans = %v", body["plans"])
	}
	want := []struct {
		code, name, priceUSD          string
		priceCents, agents, mailboxes int
	}{
		{"starter", "Starter", "4.99", 499, 12, 12},
		{"plus", "Plus", "9.99", 999, 27, 27},
		{"pro", "Pro", "19.99", 1999, 60, 60},
		{"max", "Max", "59.99", 5999, 200, 200},
	}
	for i, item := range want {
		plan := planList[i].(map[string]any)
		if len(plan) != 7 {
			t.Fatalf("plan %d keys = %v", i, plan)
		}
		if plan["code"] != item.code || plan["name"] != item.name || plan["price_usd"] != item.priceUSD ||
			plan["price_cents"].(json.Number).String() != jsonNumber(item.priceCents) ||
			plan["agents"].(json.Number).String() != jsonNumber(item.agents) ||
			plan["mailboxes"].(json.Number).String() != jsonNumber(item.mailboxes) ||
			plan["available"] != true {
			t.Fatalf("plan %d = %v", i, plan)
		}
	}
	if _, hasTopLevelPlans := body["plans"]; !hasTopLevelPlans {
		t.Fatal("catalog missing plans")
	}
	if len(body) != 2 {
		t.Fatalf("catalog top-level keys = %v", body)
	}
}

func jsonNumber(value int) string {
	return strconv.Itoa(value)
}

func TestCheckoutAndSubscriptionResponses(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(t, app, func(context.Context) error { return nil })

	rec := doRequest(t, handler, http.MethodPost, "/internal/subscription/checkout", `{"owner_account_id":"hum_owner_1","owner_email":"owner@example.test","plan":"plus"}`, testToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("checkout status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(app.createInputs) != 1 || app.createInputs[0].Plan != "plus" || app.createInputs[0].OwnerEmail != "owner@example.test" {
		t.Fatalf("create input = %+v", app.createInputs)
	}
	body := decodeJSON(t, rec)
	if body["checkout_url"] != "https://checkout.creem.test/1" {
		t.Fatalf("checkout body = %s", rec.Body.String())
	}
	projection := body["subscription"].(map[string]any)
	if projection["status"] != "pending" || projection["plan"] != "plus" || projection["plan_name"] != "Plus" ||
		projection["pending_plan"] != nil || projection["checkout_url"] != "https://checkout.creem.test/1" ||
		projection["cancel_at_period_end"] != false {
		t.Fatalf("projection = %v", projection)
	}

	// Unknown fields are rejected.
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/checkout", `{"owner_account_id":"hum_owner_1","owner_email":"o@example.test","plan":"plus","price_cents":1}`, testToken)
	wantErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/checkout", `{"owner_account_id":"hum_owner_1"}`, testToken)
	if rec.Code != http.StatusCreated {
		// The stub accepts missing fields; the real service rejects them. This
		// test only asserts unknown-field rejection and single-object decoding.
		t.Fatalf("minimal body status = %d", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/checkout", `{}`, testToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("empty object status = %d", rec.Code)
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/checkout", `{"plan":"plus"}{"plan":"pro"}`, testToken)
	wantErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")

	// GET subscription projection and null.
	rec = doRequest(t, handler, http.MethodGet, "/internal/subscription/subscription?owner_account_id=hum_owner_1", "", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("get subscription status = %d", rec.Code)
	}
	body = decodeJSON(t, rec)
	projection = body["subscription"].(map[string]any)
	wantKeys := []string{"id", "owner_account_id", "plan", "plan_name", "status", "pending_plan", "cancel_at_period_end",
		"current_period_start", "current_period_end", "entitlements", "checkout_url", "created_at", "updated_at"}
	if len(projection) != len(wantKeys) {
		t.Fatalf("projection keys = %v", projection)
	}
	for _, key := range wantKeys {
		if _, present := projection[key]; !present {
			t.Fatalf("projection missing %s: %v", key, projection)
		}
	}
	entitlements := projection["entitlements"].(map[string]any)
	if len(entitlements) != 2 || entitlements["agents"].(json.Number).String() != "27" || entitlements["mailboxes"].(json.Number).String() != "27" {
		t.Fatalf("entitlements = %v", entitlements)
	}
	if projection["pending_plan"] != nil || projection["checkout_url"] != nil {
		t.Fatalf("active projection nullable fields = %v", projection)
	}
	rec = doRequest(t, handler, http.MethodGet, "/internal/subscription/subscription?owner_account_id=hum_none", "", testToken)
	body = decodeJSON(t, rec)
	if value, present := body["subscription"]; !present || value != nil {
		t.Fatalf("null subscription body = %s", rec.Body.String())
	}

	// Portal response shape.
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/portal", `{"owner_account_id":"hum_owner_1"}`, testToken)
	body = decodeJSON(t, rec)
	if rec.Code != http.StatusOK || body["url"] != "https://portal.creem.test/cus_1" {
		t.Fatalf("portal = %d %s", rec.Code, rec.Body.String())
	}
}

func TestMutationErrorMappingAndUnknownFields(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(t, app, func(context.Context) error { return nil })

	app.upgradeFn = func(context.Context, string, string) (subscription.Subscription, error) {
		return subscription.Subscription{}, &subscription.APIError{Status: http.StatusPaymentRequired, Code: "payment_declined", Message: "payment was declined"}
	}
	rec := doRequest(t, handler, http.MethodPost, "/internal/subscription/upgrade", `{"owner_account_id":"hum_owner_1","plan":"pro"}`, testToken)
	wantErrorEnvelope(t, rec, http.StatusPaymentRequired, "payment_declined")

	app.cancelFn = func(context.Context, string) (subscription.Subscription, error) {
		return subscription.Subscription{}, &subscription.APIError{Status: http.StatusNotFound, Code: "subscription_not_found", Message: "no active subscription"}
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/cancel", `{"owner_account_id":"hum_owner_1"}`, testToken)
	wantErrorEnvelope(t, rec, http.StatusNotFound, "subscription_not_found")

	app.resumeFn = func(context.Context, string) (subscription.Subscription, error) {
		return subscription.Subscription{}, errors.New("db detail with owner@example.test")
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/resume", `{"owner_account_id":"hum_owner_1"}`, testToken)
	wantErrorEnvelope(t, rec, http.StatusInternalServerError, "internal_error")
	if strings.Contains(rec.Body.String(), "owner@example.test") {
		t.Fatalf("unexpected error leaked detail: %s", rec.Body.String())
	}

	for _, tc := range []struct {
		path string
		body string
	}{
		{"/internal/subscription/upgrade", `{"owner_account_id":"hum_owner_1","plan":"pro","product_id":"prod_x"}`},
		{"/internal/subscription/cancel", `{"owner_account_id":"hum_owner_1","mode":"immediate"}`},
		{"/internal/subscription/resume", `{"owner_account_id":"hum_owner_1","extra":true}`},
		{"/internal/subscription/portal", `{"owner_account_id":"hum_owner_1","customer_id":"cus_x"}`},
	} {
		rec := doRequest(t, handler, http.MethodPost, tc.path, tc.body, testToken)
		wantErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")
	}

	// Default success shapes.
	app.upgradeFn = nil
	app.cancelFn = nil
	app.resumeFn = nil
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/upgrade", `{"owner_account_id":"hum_owner_1","plan":"pro"}`, testToken)
	if rec.Code != http.StatusOK || decodeJSON(t, rec)["subscription"].(map[string]any)["plan"] != "pro" {
		t.Fatalf("upgrade response = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/cancel", `{"owner_account_id":"hum_owner_1"}`, testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel response = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, handler, http.MethodPost, "/internal/subscription/resume", `{"owner_account_id":"hum_owner_1"}`, testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookHandlerAuthlessSignatureAndStatusMapping(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(t, app, func(context.Context) error { return nil })
	payload := `{"id":"evt_1","eventType":"subscription.paid","object":{}}`

	// Invalid signature from provider parser -> 401 envelope, no handler call.
	app.parseFn = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{Status: http.StatusUnauthorized, Error: "invalid_signature"}
	}
	req := httptest.NewRequest(http.MethodPost, "/webhook/creem", strings.NewReader(payload))
	req.Header.Set("Creem-Signature", "bad")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	wantErrorEnvelope(t, recorder, http.StatusUnauthorized, "invalid_signature")
	if len(app.handled) != 0 {
		t.Fatal("invalid webhook must not reach handler")
	}

	// Raw body and headers are forwarded exactly; aliases work.
	app.parseFn = func(raw []byte, headers http.Header) provider.WebhookResult {
		if string(raw) != payload || headers.Get("Creem-Signature") != "sig-value" {
			t.Errorf("webhook forwarded raw=%q sig=%q", raw, headers.Get("Creem-Signature"))
		}
		return provider.WebhookResult{OK: true, Status: http.StatusOK, Event: provider.WebhookEvent{EventID: "evt_1", EventType: "subscription.paid"}}
	}
	for _, path := range []string{"/webhook/creem", "/subscription/webhook/creem", "/api/subscription/webhook/creem"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Creem-Signature", "sig-value")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusOK || decodeJSON(t, recorder)["ok"] != true {
			t.Fatalf("%s status = %d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
	if len(app.handled) != 3 {
		t.Fatalf("handled events = %d", len(app.handled))
	}

	// Ignored event -> 200 ignored.
	app.parseFn = func([]byte, http.Header) provider.WebhookResult {
		return provider.WebhookResult{OK: true, Ignored: true, Status: http.StatusOK, Event: provider.WebhookEvent{EventID: "evt_x", EventType: "refund.created"}}
	}
	rec := doRequest(t, handler, http.MethodPost, "/webhook/creem", payload, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ignored status = %d", rec.Code)
	}
	body := decodeJSON(t, rec)
	if body["ok"] != true || body["ignored"] != true {
		t.Fatalf("ignored body = %s", rec.Body.String())
	}

	// Sync failure -> 503 envelope so Creem retries.
	app.parseFn = nil
	app.handleFn = func(context.Context, provider.WebhookEvent) error {
		return &subscription.APIError{Status: http.StatusServiceUnavailable, Code: "entitlement_sync_failed", Message: "entitlement sync failed"}
	}
	rec = doRequest(t, handler, http.MethodPost, "/webhook/creem", payload, "")
	wantErrorEnvelope(t, rec, http.StatusServiceUnavailable, "entitlement_sync_failed")

	// 404 unknown subscription is explicit.
	app.handleFn = func(context.Context, provider.WebhookEvent) error {
		return &subscription.APIError{Status: http.StatusNotFound, Code: "subscription_not_found", Message: "subscription not found"}
	}
	rec = doRequest(t, handler, http.MethodPost, "/webhook/creem", payload, "")
	wantErrorEnvelope(t, rec, http.StatusNotFound, "subscription_not_found")
}

func TestPanicRecoveryHidesDetail(t *testing.T) {
	app := newStubApp()
	app.panicCatalog = true
	handler := newTestAPI(t, app, func(context.Context) error { return nil })
	rec := doRequest(t, handler, http.MethodGet, "/internal/subscription/catalog", "", testToken)
	wantErrorEnvelope(t, rec, http.StatusInternalServerError, "internal_error")
	if strings.Contains(rec.Body.String(), "secret panic value") {
		t.Fatalf("panic detail leaked: %s", rec.Body.String())
	}
}
