package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
)

const (
	testToken   = "internal-secret-token"
	testOrderID = "mord_0123456789abcdef0123456789abcdef"
)

var testTimeValue = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

func defaultCatalog() payment.Catalog {
	return payment.Catalog{
		UnitPriceUSD: "0.20",
		MinQuantity:  20,
		TermMonths:   12,
		Currency:     "USD",
		Providers: []payment.CatalogProvider{
			{ID: "waffo", Label: "Waffo", Available: true},
			{ID: "creem", Label: "Creem", Available: false},
		},
		DefaultProvider: "waffo",
	}
}

func defaultOrder() payment.Order {
	paidAt := testTimeValue
	grantedAt := testTimeValue
	expiresAt := testTimeValue.Add(time.Hour)
	return payment.Order{
		ID:                testOrderID,
		BuyerAccountID:    "hum_buyer_1",
		BuyerEmail:        "buyer@example.test",
		OwnerAccountID:    "hum_owner_1",
		AgentID:           "agt_agent_1",
		Quantity:          20,
		UnitPriceCents:    20,
		AmountCents:       400,
		Currency:          "USD",
		TermMonths:        12,
		Provider:          "waffo",
		ProviderSessionID: "sess_1",
		CheckoutURL:       "https://checkout.example.test/1",
		ExpiresAt:         &expiresAt,
		Status:            payment.StatusGranted,
		CreatedAt:         testTimeValue,
		UpdatedAt:         testTimeValue,
		PaidAt:            &paidAt,
		GrantedAt:         &grantedAt,
	}
}

type stubApp struct {
	catalog      payment.Catalog
	createFn     func(context.Context, payment.CreateOrderInput) (payment.Order, error)
	getFn        func(context.Context, string) (payment.Order, bool, error)
	parseFn      func(string, []byte, http.Header) (provider.WebhookResult, bool)
	handleFn     func(context.Context, provider.WebhookEvent) error
	createInputs []payment.CreateOrderInput
	getIDs       []string
	parseCalls   []string
	parsedBodies [][]byte
	handled      []provider.WebhookEvent
	panicCreate  bool
}

func newStubApp() *stubApp {
	return &stubApp{catalog: defaultCatalog()}
}

func (a *stubApp) Catalog() payment.Catalog { return a.catalog }

func (a *stubApp) CreateOrder(_ context.Context, in payment.CreateOrderInput) (payment.Order, error) {
	a.createInputs = append(a.createInputs, in)
	if a.panicCreate {
		panic("secret panic value")
	}
	if a.createFn != nil {
		return a.createFn(context.Background(), in)
	}
	order := defaultOrder()
	order.BuyerAccountID = in.BuyerAccountID
	order.BuyerEmail = in.BuyerEmail
	order.OwnerAccountID = in.OwnerAccountID
	order.AgentID = in.AgentID
	order.Quantity = in.Quantity
	order.AmountCents = int64(in.Quantity) * 20
	order.Provider = in.Provider
	order.Status = payment.StatusPending
	order.CheckoutURL = "https://checkout.example.test/1"
	order.PaidAt = nil
	order.GrantedAt = nil
	return order, nil
}

func (a *stubApp) GetOrder(_ context.Context, id string) (payment.Order, bool, error) {
	a.getIDs = append(a.getIDs, id)
	if a.getFn != nil {
		return a.getFn(context.Background(), id)
	}
	if id == testOrderID {
		return defaultOrder(), true, nil
	}
	return payment.Order{}, false, nil
}

func (a *stubApp) ParseWebhook(name string, raw []byte, headers http.Header) (provider.WebhookResult, bool) {
	a.parseCalls = append(a.parseCalls, name)
	a.parsedBodies = append(a.parsedBodies, append([]byte(nil), raw...))
	if a.parseFn != nil {
		return a.parseFn(name, raw, headers)
	}
	return provider.WebhookResult{OK: true, Ignored: true, Status: http.StatusOK}, true
}

func (a *stubApp) HandleWebhook(_ context.Context, event provider.WebhookEvent) error {
	a.handled = append(a.handled, event)
	if a.handleFn != nil {
		return a.handleFn(context.Background(), event)
	}
	return nil
}

func newTestAPI(app Application, ping func(context.Context) error) *API {
	return New(app, ping, Options{
		InternalToken: testToken,
		Logger:        log.New(io.Discard, "", 0),
	})
}

func serve(handler http.Handler, method, target, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return decoded
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodeBody(t, rec)
	envelope, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", rec.Body.String())
	}
	code, _ := envelope["code"].(string)
	return code
}

func TestInternalAuthRequiresConstantTimeBearerToken(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(app, nil).Handler()

	for _, tc := range []struct {
		name   string
		header string
	}{
		{"missing", ""},
		{"wrong token", "Bearer wrong-token"},
		{"missing bearer", "internal-secret-token"},
		{"wrong scheme", "Basic internal-secret-token"},
		{"empty bearer", "Bearer "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/internal/mailpay/catalog", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthorized" {
				t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("401 must include WWW-Authenticate")
			}
		})
	}
	for _, target := range []string{"/internal/mailpay/catalog", "/internal/mailpay/orders"} {
		method := http.MethodGet
		if target == "/internal/mailpay/orders" {
			method = http.MethodPost
		}
		rec := serve(handler, method, target, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth = %d", method, target, rec.Code)
		}
	}
	for _, target := range []string{"/internal/mailpay/orders/" + testOrderID} {
		rec := serve(handler, http.MethodGet, target, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without auth = %d", target, rec.Code)
		}
	}
	if !secureEqualString("abc", "abc") || secureEqualString("abc", "abd") || secureEqualString("abc", "abcd") {
		t.Fatal("secureEqualString comparison is wrong")
	}
}

func TestCatalogEndpointShapeAndAuth(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(app, nil).Handler()
	rec := serve(handler, http.MethodGet, "/internal/mailpay/catalog", "", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("headers = %v", rec.Header())
	}
	var got payment.Catalog
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if !reflect.DeepEqual(got, app.catalog) {
		t.Fatalf("catalog = %+v, want %+v", got, app.catalog)
	}
	if app.createInputs != nil || app.handled != nil {
		t.Fatal("catalog must not call other application methods")
	}
}

func TestCreateOrderEndpoint(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(app, nil).Handler()
	body := `{"buyer_account_id":"hum_buyer_1","buyer_email":"buyer@example.test","owner_account_id":"hum_owner_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo"}`
	rec := serve(handler, http.MethodPost, "/internal/mailpay/orders", body, testToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(app.createInputs) != 1 {
		t.Fatalf("CreateOrder input count = %d", len(app.createInputs))
	}
	if app.createInputs[0] != (payment.CreateOrderInput{
		BuyerAccountID: "hum_buyer_1", BuyerEmail: "buyer@example.test", OwnerAccountID: "hum_owner_1", AgentID: "agt_agent_1", Quantity: 20, Provider: "waffo",
	}) {
		t.Fatalf("input = %+v", app.createInputs[0])
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "buyer_email") || strings.Contains(raw, "buyer@example.test") {
		t.Fatalf("order response must not expose buyer email: %s", raw)
	}
	if strings.Contains(raw, "provider_session_id") || strings.Contains(raw, "provider_order_id") || strings.Contains(raw, "failure_reason") {
		t.Fatalf("order response must not expose provider internals: %s", raw)
	}
	bodyMap := decodeBody(t, rec)
	order, _ := bodyMap["order"].(map[string]any)
	checkOrderFields(t, order)
	if order["status"] != "pending" || order["amount_usd"] != "4.00" || order["unit_price_usd"] != "0.20" ||
		order["checkout_url"] != "https://checkout.example.test/1" || order["paid_at"] != nil || order["granted_at"] != nil {
		t.Fatalf("order = %+v", order)
	}
	if order["buyer_account_id"] != "hum_buyer_1" || order["owner_account_id"] != "hum_owner_1" || order["agent_id"] != "agt_agent_1" {
		t.Fatalf("order owner fields = %+v", order)
	}

	// Client-supplied pricing fields are unknown and must be rejected before the
	// application is invoked.
	before := len(app.createInputs)
	for _, bad := range []string{
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo","amount":1}`,
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo","amount_cents":400}`,
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo","unit_price_cents":1}`,
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":"20","provider":"waffo"}`,
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20.5,"provider":"waffo"}`,
		`{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo"} {"extra":true}`,
		`{"buyer_account_id":`,
		``,
	} {
		rec := serve(handler, http.MethodPost, "/internal/mailpay/orders", bad, testToken)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_request" {
			t.Fatalf("bad body %q => %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	if len(app.createInputs) != before {
		t.Fatal("invalid requests must not call CreateOrder")
	}
}

func TestCreateOrderEndpointAcceptsOwnerOnlyAndLegacyAgentBody(t *testing.T) {
	cases := []struct {
		name           string
		body           string
		ownerAccountID string
		agentID        string
	}{
		{
			name:           "owner only",
			body:           `{"buyer_account_id":"hum_buyer_1","owner_account_id":"hum_owner_1","quantity":20,"provider":"waffo"}`,
			ownerAccountID: "hum_owner_1",
			agentID:        "",
		},
		{
			name:           "legacy agent only",
			body:           `{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo"}`,
			ownerAccountID: "",
			agentID:        "agt_agent_1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newStubApp()
			handler := newTestAPI(app, nil).Handler()
			rec := serve(handler, http.MethodPost, "/internal/mailpay/orders", tc.body, testToken)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if len(app.createInputs) != 1 || app.createInputs[0].OwnerAccountID != tc.ownerAccountID || app.createInputs[0].AgentID != tc.agentID {
				t.Fatalf("inputs = %+v", app.createInputs)
			}
			bodyMap := decodeBody(t, rec)
			order, _ := bodyMap["order"].(map[string]any)
			checkOrderFields(t, order)
			if order["owner_account_id"] != tc.ownerAccountID || order["agent_id"] != tc.agentID {
				t.Fatalf("order owner fields = %+v", order)
			}
		})
	}
}

func checkOrderFields(t *testing.T, order map[string]any) {
	t.Helper()
	expected := []string{
		"id", "buyer_account_id", "owner_account_id", "agent_id", "quantity", "unit_price_usd", "amount_usd",
		"currency", "term_months", "provider", "status", "checkout_url", "expires_at",
		"created_at", "paid_at", "granted_at",
	}
	if len(order) != len(expected) {
		t.Fatalf("order keys = %v", order)
	}
	for _, key := range expected {
		if _, ok := order[key]; !ok {
			t.Fatalf("order missing %s: %+v", key, order)
		}
	}
}

func TestCreateOrderEndpointMapsErrors(t *testing.T) {
	app := newStubApp()
	app.createFn = func(context.Context, payment.CreateOrderInput) (payment.Order, error) {
		return payment.Order{}, &payment.APIError{Status: 503, Code: "provider_unavailable", Message: "provider unavailable", Field: "provider"}
	}
	handler := newTestAPI(app, nil).Handler()
	body := `{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"creem"}`
	rec := serve(handler, http.MethodPost, "/internal/mailpay/orders", body, testToken)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "provider_unavailable" {
		t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
	}
	app.createFn = func(context.Context, payment.CreateOrderInput) (payment.Order, error) {
		return payment.Order{}, errors.New("database error containing buyer@example.test")
	}
	rec = serve(handler, http.MethodPost, "/internal/mailpay/orders", body, testToken)
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal_error" {
		t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "buyer@example.test") || strings.Contains(rec.Body.String(), "database error") {
		t.Fatalf("internal error leaked: %s", rec.Body.String())
	}
}

func TestCreateOrderEndpointEnforcesBodyLimit(t *testing.T) {
	app := newStubApp()
	api := New(app, nil, Options{InternalToken: testToken, MaxBodyBytes: 32, Logger: log.New(io.Discard, "", 0)})
	body := `{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo"}`
	rec := serve(api.Handler(), http.MethodPost, "/internal/mailpay/orders", body, testToken)
	if rec.Code != http.StatusRequestEntityTooLarge || errorCode(t, rec) != "request_too_large" {
		t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
	}
	if len(app.createInputs) != 0 {
		t.Fatal("oversized body must not call CreateOrder")
	}
}

func TestGetOrderEndpoint(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(app, nil).Handler()
	rec := serve(handler, http.MethodGet, "/internal/mailpay/orders/"+testOrderID, "", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "buyer@example.test") || strings.Contains(rec.Body.String(), "buyer_email") {
		t.Fatalf("GET order must not expose buyer email: %s", rec.Body.String())
	}
	bodyMap := decodeBody(t, rec)
	order, _ := bodyMap["order"].(map[string]any)
	checkOrderFields(t, order)
	if order["status"] != "granted" || order["expires_at"] == nil || order["paid_at"] == nil || order["granted_at"] == nil {
		t.Fatalf("order = %+v", order)
	}
	if order["owner_account_id"] != "hum_owner_1" || order["agent_id"] != "agt_agent_1" {
		t.Fatalf("order owner fields = %+v", order)
	}
	for _, key := range []string{"expires_at", "paid_at", "granted_at", "created_at"} {
		text, _ := order[key].(string)
		if _, err := time.Parse(time.RFC3339, text); err != nil {
			t.Fatalf("%s = %q is not RFC3339: %v", key, text, err)
		}
	}
	if len(app.getIDs) != 1 || app.getIDs[0] != testOrderID {
		t.Fatalf("GetOrder ids = %v", app.getIDs)
	}

	rec = serve(handler, http.MethodGet, "/internal/mailpay/orders/mord_missing", "", testToken)
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "order_not_found" {
		t.Fatalf("missing order = %d %s", rec.Code, rec.Body.String())
	}
	app.getFn = func(context.Context, string) (payment.Order, bool, error) {
		return payment.Order{}, false, errors.New("db detail with buyer@example.test")
	}
	rec = serve(handler, http.MethodGet, "/internal/mailpay/orders/"+testOrderID, "", testToken)
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal_error" {
		t.Fatalf("generic error = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "buyer@example.test") {
		t.Fatalf("internal error leaked: %s", rec.Body.String())
	}
}

func TestWebhookRoutesAcceptBothPrefixesAndNoInternalAuth(t *testing.T) {
	routes := []struct {
		path     string
		provider string
	}{
		{"/mailpay/webhook/waffo", "waffo"},
		{"/api/mailpay/webhook/waffo", "waffo"},
		{"/mailpay/webhook/creem", "creem"},
		{"/api/mailpay/webhook/creem", "creem"},
	}
	for _, route := range routes {
		t.Run(route.path, func(t *testing.T) {
			app := newStubApp()
			event := provider.WebhookEvent{
				Provider: provider.Name(route.provider), EventType: "order.completed", EventID: "evt_1",
				DedupeKey: "waffo:order.completed:evt_1", IdempotencyKey: "waffo:evt_1", OrderID: testOrderID,
			}
			app.parseFn = func(name string, raw []byte, headers http.Header) (provider.WebhookResult, bool) {
				if name != route.provider {
					t.Errorf("provider = %q, want %q", name, route.provider)
				}
				if string(raw) != `{"probe":true}` {
					t.Errorf("raw body = %q", string(raw))
				}
				if headers.Get("X-Probe") != "1" {
					t.Errorf("request headers were not forwarded: %v", headers)
				}
				return provider.WebhookResult{OK: true, Status: http.StatusOK, Event: event}, true
			}
			handler := newTestAPI(app, nil).Handler()
			req := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(`{"probe":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Probe", "1")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			body := decodeBody(t, rec)
			if body["ok"] != true {
				t.Fatalf("body = %+v", body)
			}
			if len(app.handled) != 1 || app.handled[0].OrderID != testOrderID || app.handled[0].IdempotencyKey != "waffo:evt_1" {
				t.Fatalf("handled events = %+v", app.handled)
			}
			if len(app.parseCalls) != 1 || app.parseCalls[0] != route.provider {
				t.Fatalf("parse calls = %v", app.parseCalls)
			}
		})
	}
}

func TestWebhookStatusMapping(t *testing.T) {
	t.Run("invalid signature", func(t *testing.T) {
		app := newStubApp()
		app.parseFn = func(string, []byte, http.Header) (provider.WebhookResult, bool) {
			return provider.WebhookResult{Status: http.StatusUnauthorized, Error: "invalid_signature"}, true
		}
		rec := serve(newTestAPI(app, nil).Handler(), http.MethodPost, "/mailpay/webhook/waffo", `{}`, "")
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_signature" {
			t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
		}
		if len(app.handled) != 0 {
			t.Fatal("invalid webhook must not be handled")
		}
	})
	t.Run("provider unavailable", func(t *testing.T) {
		app := newStubApp()
		app.parseFn = func(string, []byte, http.Header) (provider.WebhookResult, bool) {
			return provider.WebhookResult{Status: http.StatusServiceUnavailable, Error: "provider_unavailable"}, false
		}
		rec := serve(newTestAPI(app, nil).Handler(), http.MethodPost, "/api/mailpay/webhook/creem", `{}`, "")
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "provider_unavailable" {
			t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("ignored event", func(t *testing.T) {
		app := newStubApp()
		app.parseFn = func(string, []byte, http.Header) (provider.WebhookResult, bool) {
			return provider.WebhookResult{OK: true, Ignored: true, Status: http.StatusOK}, true
		}
		rec := serve(newTestAPI(app, nil).Handler(), http.MethodPost, "/mailpay/webhook/waffo", `{}`, "")
		if rec.Code != http.StatusOK || decodeBody(t, rec)["ignored"] != true {
			t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
		}
		if len(app.handled) != 0 {
			t.Fatal("ignored event must not be handled")
		}
	})
	t.Run("grant failure is retryable 503", func(t *testing.T) {
		app := newStubApp()
		app.parseFn = func(string, []byte, http.Header) (provider.WebhookResult, bool) {
			return provider.WebhookResult{OK: true, Status: http.StatusOK, Event: provider.WebhookEvent{
				Provider: provider.NameWaffo, EventType: "order.completed", EventID: "evt_1",
				DedupeKey: "waffo:order.completed:evt_1", IdempotencyKey: "waffo:evt_1", OrderID: testOrderID,
			}}, true
		}
		app.handleFn = func(context.Context, provider.WebhookEvent) error {
			return &payment.APIError{Status: http.StatusServiceUnavailable, Code: "grant_failed", Message: "mailbox quota grant failed; retry expected"}
		}
		rec := serve(newTestAPI(app, nil).Handler(), http.MethodPost, "/mailpay/webhook/waffo", `{}`, "")
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "grant_failed" {
			t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("unexpected error is generic 500", func(t *testing.T) {
		app := newStubApp()
		app.parseFn = func(string, []byte, http.Header) (provider.WebhookResult, bool) {
			return provider.WebhookResult{OK: true, Status: http.StatusOK, Event: provider.WebhookEvent{
				Provider: provider.NameWaffo, EventType: "order.completed", EventID: "evt_1",
				DedupeKey: "waffo:order.completed:evt_1", IdempotencyKey: "waffo:evt_1", OrderID: testOrderID,
			}}, true
		}
		app.handleFn = func(context.Context, provider.WebhookEvent) error {
			return errors.New("database detail buyer@example.test")
		}
		rec := serve(newTestAPI(app, nil).Handler(), http.MethodPost, "/mailpay/webhook/waffo", `{}`, "")
		if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal_error" {
			t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "buyer@example.test") || strings.Contains(rec.Body.String(), "database detail") {
			t.Fatalf("unexpected error leaked: %s", rec.Body.String())
		}
	})
}

func TestWebhookBodyLimit(t *testing.T) {
	app := newStubApp()
	api := New(app, nil, Options{InternalToken: testToken, MaxBodyBytes: 4, Logger: log.New(io.Discard, "", 0)})
	rec := serve(api.Handler(), http.MethodPost, "/mailpay/webhook/waffo", `{"too":"large"}`, "")
	if rec.Code != http.StatusRequestEntityTooLarge || errorCode(t, rec) != "request_too_large" {
		t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
	}
	if len(app.parseCalls) != 0 {
		t.Fatal("oversized webhook must not be parsed")
	}
}

func TestHealthEndpoints(t *testing.T) {
	app := newStubApp()
	handler := newTestAPI(app, func(context.Context) error { return nil }).Handler()

	rec := serve(handler, http.MethodGet, "/healthz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d %s", rec.Code, rec.Body.String())
	}
	var liveness health.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &liveness); err != nil || liveness.Status != health.StatusOK || liveness.Service != "mailpay" {
		t.Fatalf("liveness = %+v err=%v", liveness, err)
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("healthz must not expose configuration: %s", rec.Body.String())
	}

	rec = serve(handler, http.MethodGet, "/readyz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d %s", rec.Code, rec.Body.String())
	}
	var ready health.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &ready); err != nil || ready.Status != health.StatusReady {
		t.Fatalf("readiness = %+v err=%v", ready, err)
	}
	checks := map[string]health.Check{}
	for _, check := range ready.Checks {
		checks[check.Name] = check
	}
	for _, name := range []string{"postgres", "provider_waffo", "provider_creem", "payment_providers"} {
		if _, ok := checks[name]; !ok {
			t.Fatalf("readiness missing %s: %+v", name, ready.Checks)
		}
	}
	if checks["provider_waffo"].Status != health.StatusReady || checks["provider_creem"].Status != health.StatusNotReady || !checks["provider_creem"].Optional {
		t.Fatalf("provider checks = %+v", checks)
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("readyz must not expose configuration: %s", rec.Body.String())
	}
	if len(app.parseCalls) != 0 || len(app.createInputs) != 0 {
		t.Fatal("health endpoints must not invoke business methods")
	}

	// Database ping failure makes the service not ready.
	handler = newTestAPI(app, func(context.Context) error { return errors.New("ping failed with db-secret") }).Handler()
	rec = serve(handler, http.MethodGet, "/readyz", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with ping failure = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "db-secret") {
		t.Fatalf("readyz leaked ping error detail: %s", rec.Body.String())
	}
	// Liveness is unaffected by a failing dependency.
	rec = serve(handler, http.MethodGet, "/healthz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz with ping failure = %d", rec.Code)
	}
	// No provider configured also makes readiness fail.
	app = newStubApp()
	app.catalog.Providers = []payment.CatalogProvider{
		{ID: "waffo", Label: "Waffo", Available: false},
		{ID: "creem", Label: "Creem", Available: false},
	}
	app.catalog.DefaultProvider = ""
	handler = newTestAPI(app, func(context.Context) error { return nil }).Handler()
	rec = serve(handler, http.MethodGet, "/readyz", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with no providers = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPanicRecoveryReturnsGeneric500(t *testing.T) {
	app := newStubApp()
	app.panicCreate = true
	handler := newTestAPI(app, nil).Handler()
	body := `{"buyer_account_id":"hum_buyer_1","agent_id":"agt_agent_1","quantity":20,"provider":"waffo"}`
	rec := serve(handler, http.MethodPost, "/internal/mailpay/orders", body, testToken)
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal_error" {
		t.Fatalf("status/body = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret panic value") {
		t.Fatalf("panic value leaked: %s", rec.Body.String())
	}
}
