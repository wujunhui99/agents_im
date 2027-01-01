package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCreemCreateCheckoutUsesCustomPriceAndProductionCapableBase(t *testing.T) {
	var (
		gotURL, gotMethod, gotAPIKey string
		gotBody                      map[string]any
	)
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		gotMethod = r.Method
		gotAPIKey = r.Header.Get("x-api-key")
		raw, _ := io.ReadAll(r.Body)
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&gotBody); err != nil {
			t.Errorf("decode Creem request: %v", err)
		}
		return httpJSONResponse(http.StatusOK, `{"id":"chk_1","checkout_url":"https://checkout.creem.io/1","expires_at":"2026-02-01T00:00:00.000Z"}`), nil
	})
	p := newCreemTestProvider(t, "https://test-api.creem.io", transport)
	successURL := "https://mail.agtim.io/billing/success?order=" + testMailOrderID
	result, err := p.CreateCheckout(context.Background(), CheckoutRequest{
		OrderID:        testMailOrderID,
		BuyerAccountID: "hum_1",
		BuyerEmail:     "buyer@example.test",
		AgentID:        "agt_1",
		Quantity:       20,
		AmountCents:    400,
		Currency:       "USD",
		SuccessURL:     successURL,
	})
	if err != nil {
		t.Fatalf("CreateCheckout: %v", err)
	}
	if gotMethod != http.MethodPost || gotURL != "https://test-api.creem.io/v1/checkouts" {
		t.Fatalf("request = %s %s", gotMethod, gotURL)
	}
	if gotAPIKey != "creem_test_key" {
		t.Fatalf("x-api-key = %q", gotAPIKey)
	}
	if gotBody["request_id"] != testMailOrderID || gotBody["product_id"] != "prod_mail" ||
		gotBody["success_url"] != successURL {
		t.Fatalf("body = %+v", gotBody)
	}
	if fmt.Sprint(gotBody["units"]) != "1" || fmt.Sprint(gotBody["custom_price"]) != "400" {
		t.Fatalf("units/custom_price = %v/%v", gotBody["units"], gotBody["custom_price"])
	}
	metadata, _ := gotBody["metadata"].(map[string]any)
	if metadata["mail_order_id"] != testMailOrderID || metadata["agent_id"] != "agt_1" || metadata["quantity"] != "20" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if _, hasOwner := metadata["owner_account_id"]; hasOwner {
		t.Fatalf("legacy checkout metadata must not include an empty owner_account_id: %+v", metadata)
	}
	customer, _ := gotBody["customer"].(map[string]any)
	if customer["email"] != "buyer@example.test" {
		t.Fatalf("customer = %+v", customer)
	}
	if result.CheckoutURL != "https://checkout.creem.io/1" || result.SessionID != "chk_1" {
		t.Fatalf("result = %+v", result)
	}
	if result.ExpiresAt == nil || !result.ExpiresAt.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expiresAt = %v", result.ExpiresAt)
	}
}

func TestCreemCreateCheckoutOwnerOnlyMetadata(t *testing.T) {
	var gotBody map[string]any
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&gotBody); err != nil {
			t.Errorf("decode Creem request: %v", err)
		}
		return httpJSONResponse(http.StatusOK, `{"id":"chk_owner_1","checkout_url":"https://checkout.creem.io/owner","expires_at":"2026-02-01T00:00:00.000Z"}`), nil
	})
	p := newCreemTestProvider(t, "https://test-api.creem.io", transport)
	_, err := p.CreateCheckout(context.Background(), CheckoutRequest{
		OrderID:        testMailOrderID,
		BuyerAccountID: "hum_1",
		OwnerAccountID: "hum_owner_1",
		Quantity:       20,
		AmountCents:    400,
		Currency:       "USD",
		SuccessURL:     "https://mail.agtim.io/billing/success?order=" + testMailOrderID,
	})
	if err != nil {
		t.Fatalf("CreateCheckout: %v", err)
	}
	metadata, _ := gotBody["metadata"].(map[string]any)
	if metadata["mail_order_id"] != testMailOrderID || metadata["owner_account_id"] != "hum_owner_1" || metadata["quantity"] != "20" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if _, hasAgent := metadata["agent_id"]; hasAgent {
		t.Fatalf("owner-only checkout metadata must omit agent_id: %+v", metadata)
	}
}

func TestCreemConfigAllowsProductionAndTestAPIsButRequiresHTTPS(t *testing.T) {
	base := CreemOptions{
		APIKey:        "api-key-secret-value",
		WebhookSecret: "webhook-secret-value",
		ProductID:     "prod_mail",
	}
	for _, url := range []string{"https://api.creem.io", "https://test-api.creem.io", ""} {
		opts := base
		opts.APIBaseURL = url
		p, err := NewCreem(opts)
		if err != nil {
			t.Fatalf("base %q must be accepted: %v", url, err)
		}
		if p.Environment() != "production" {
			t.Fatalf("default CREEM_ENV = %q, want production", p.Environment())
		}
	}
	for _, url := range []string{"http://api.creem.io", "http://test-api.creem.io", "ftp://api.creem.io"} {
		opts := base
		opts.APIBaseURL = url
		if _, err := NewCreem(opts); err == nil || !IsConfigError(err) {
			t.Fatalf("base %q must be rejected with a config error, got %v", url, err)
		}
	}
	opts := base
	opts.Env = "test"
	p, err := NewCreem(opts)
	if err != nil || p.Environment() != "test" {
		t.Fatalf("MAILPAY_CREEM_ENV=test: p=%v err=%v", p, err)
	}
	opts.Env = "staging"
	if _, err := NewCreem(opts); err == nil || !IsConfigError(err) {
		t.Fatalf("invalid CREEM_ENV must fail, got %v", err)
	}
}

func TestCreemMissingConfigurationNamesVariablesWithoutValues(t *testing.T) {
	_, err := NewCreem(CreemOptions{APIKey: "api-key-secret-value", ProductID: "prod_mail"})
	if err == nil || !IsConfigError(err) {
		t.Fatalf("err = %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, "MAILPAY_CREEM_WEBHOOK_SECRET") {
		t.Fatalf("error %q must name CREEM_WEBHOOK_SECRET", message)
	}
	if strings.Contains(message, "api-key-secret-value") {
		t.Fatalf("error leaked API key: %s", message)
	}
	if _, err := NewCreem(CreemOptions{}); err == nil || !strings.Contains(err.Error(), "MAILPAY_CREEM_API_KEY") || !strings.Contains(err.Error(), "MAILPAY_CREEM_MAIL_PRODUCT_ID") {
		t.Fatalf("missing all: %v", err)
	}
}

func TestCreemCreateCheckoutErrorAndMalformedResponses(t *testing.T) {
	t.Run("api error", func(t *testing.T) {
		transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return httpJSONResponse(http.StatusBadRequest, `{"message":"bad request","code":"invalid"}`), nil
		})
		p := newCreemTestProvider(t, "https://api.creem.io", transport)
		_, err := p.CreateCheckout(context.Background(), CheckoutRequest{
			OrderID: testMailOrderID, AgentID: "agt_1", Quantity: 20, AmountCents: 400, Currency: "USD",
			SuccessURL: "https://mail.agtim.io/billing/success?order=" + testMailOrderID,
		})
		apiErr, ok := err.(*CreemAPIError)
		if !ok || apiErr.Status != http.StatusBadRequest || apiErr.Message != "bad request" || apiErr.Code != "invalid" {
			t.Fatalf("err = %#v", err)
		}
	})
	t.Run("missing checkout_url", func(t *testing.T) {
		transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return httpJSONResponse(http.StatusOK, `{"id":"chk_1"}`), nil
		})
		p := newCreemTestProvider(t, "https://api.creem.io", transport)
		_, err := p.CreateCheckout(context.Background(), CheckoutRequest{
			OrderID: testMailOrderID, AgentID: "agt_1", Quantity: 20, AmountCents: 400, Currency: "USD",
			SuccessURL: "https://mail.agtim.io/billing/success?order=" + testMailOrderID,
		})
		if err == nil {
			t.Fatal("missing checkout_url must fail")
		}
	})
}

func creemCompletedPayload(orderID, eventID, productID, amount, currency string) []byte {
	return []byte(fmt.Sprintf(`{"id":"%s","eventType":"checkout.completed","created_at":1728734327412,"object":{"id":"chk_1","object":"checkout","request_id":"%s","status":"completed","metadata":{"mail_order_id":"%s","agent_id":"agt_1","quantity":"20"},"product":{"id":"%s","object":"product"},"units":1,"order":{"object":"order","id":"ord_1","product":"%s","amount":%s,"currency":"%s","status":"paid","transaction":"tran_1"}}}`,
		eventID, orderID, orderID, productID, productID, amount, currency))
}

func creemSignedRequest(secret string, payload []byte, prefix bool) http.Header {
	signature := creemTestSign(secret, payload)
	if prefix {
		signature = "sha256=" + signature
	}
	return http.Header{"Creem-Signature": []string{signature}}
}

func TestCreemWebhookVerifiesHMACAndParsesCheckoutCompleted(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	payload := creemCompletedPayload(testMailOrderID, "evt_1", "prod_mail", "400", "USD")
	for _, prefix := range []bool{false, true} {
		res := p.ParseWebhook(payload, creemSignedRequest("whsec_test", payload, prefix))
		if !res.OK || res.Ignored {
			t.Fatalf("prefix=%v result = %+v", prefix, res)
		}
		event := res.Event
		if event.Provider != NameCreem || event.EventType != "checkout.completed" || event.EventID != "evt_1" ||
			event.DedupeKey != "creem:checkout.completed:evt_1" || event.IdempotencyKey != "creem:evt_1" ||
			event.OrderID != testMailOrderID || event.OwnerAccountID != "" || event.AgentID != "agt_1" || event.Quantity != 20 ||
			event.ProviderOrderID != "ord_1" || event.ProviderPaymentID != "tran_1" ||
			event.Currency != "USD" || event.AmountCents == nil || *event.AmountCents != 400 {
			t.Fatalf("event = %+v", event)
		}
	}
	// Uppercase hex with sha256= prefix is accepted too.
	header := creemSignedRequest("whsec_test", payload, true)
	header.Set("Creem-Signature", strings.ToUpper(header.Get("Creem-Signature")))
	if res := p.ParseWebhook(payload, header); !res.OK {
		t.Fatalf("uppercase signature = %+v", res)
	}
	// Tampered body fails HMAC verification.
	tampered := []byte(strings.Replace(string(payload), `"amount":400`, `"amount":401`, 1))
	if bad := p.ParseWebhook(tampered, creemSignedRequest("whsec_test", payload, false)); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("tampered = %+v", bad)
	}
	if bad := p.ParseWebhook(payload, http.Header{}); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "missing_signature" {
		t.Fatalf("missing signature = %+v", bad)
	}
	if bad := p.ParseWebhook(payload, http.Header{"Creem-Signature": []string{strings.Repeat("0", 64)}}); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("wrong signature = %+v", bad)
	}
	// Unrelated event types are acknowledged and ignored.
	ignored := []byte(`{"id":"evt_x","eventType":"refund.created","object":{}}`)
	if got := p.ParseWebhook(ignored, creemSignedRequest("whsec_test", ignored, false)); !got.OK || !got.Ignored {
		t.Fatalf("ignored event = %+v", got)
	}
}

func TestCreemWebhookParsesOwnerMetadataAndToleratesMissingLegacyFields(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	payload := []byte(fmt.Sprintf(`{"id":"evt_owner_1","eventType":"checkout.completed","object":{"id":"chk_1","request_id":"%s","status":"completed","metadata":{"mail_order_id":"%s","owner_account_id":"hum_owner_1","quantity":"20"},"product":{"id":"prod_mail"},"order":{"id":"ord_1","product":"prod_mail","amount":400,"currency":"USD","status":"paid","transaction":"tran_1"}}}`, testMailOrderID, testMailOrderID))
	res := p.ParseWebhook(payload, creemSignedRequest("whsec_test", payload, false))
	if !res.OK || res.Ignored {
		t.Fatalf("result = %+v", res)
	}
	if res.Event.OwnerAccountID != "hum_owner_1" || res.Event.AgentID != "" || res.Event.OrderID != testMailOrderID {
		t.Fatalf("event = %+v", res.Event)
	}
}

func TestCreemWebhookFallbackAndRejections(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	check := func(t *testing.T, payload []byte, status int, code string) {
		t.Helper()
		got := p.ParseWebhook(payload, creemSignedRequest("whsec_test", payload, false))
		if got.OK || got.Status != status || got.Error != code {
			t.Fatalf("result = %+v; want status %d code %s", got, status, code)
		}
	}
	t.Run("request_id fallback when metadata lacks mail_order_id", func(t *testing.T) {
		payload := []byte(fmt.Sprintf(`{"id":"evt_fallback","eventType":"checkout.completed","object":{"request_id":"%s","status":"completed","metadata":{"agent_id":"agt_1","quantity":"20"},"product":{"id":"prod_mail"},"order":{"id":"ord_1","product":"prod_mail","amount":400,"currency":"USD","status":"paid"}}}`, testMailOrderID))
		got := p.ParseWebhook(payload, creemSignedRequest("whsec_test", payload, false))
		if !got.OK || got.Event.OrderID != testMailOrderID || got.Event.ProviderPaymentID != "ord_1" {
			t.Fatalf("fallback = %+v", got)
		}
	})

	base := string(creemCompletedPayload(testMailOrderID, "evt_1", "prod_mail", "400", "USD"))
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{
			name:   "metadata and request_id mismatch",
			body:   strings.Replace(base, `"request_id":"`+testMailOrderID+`"`, `"request_id":"mord_other"`, 1),
			status: 400, code: "order_id_mismatch",
		},
		{
			name:   "product mismatch",
			body:   strings.Replace(base, `"product":{"id":"prod_mail","object":"product"}`, `"product":{"id":"prod_other","object":"product"}`, 1),
			status: 400, code: "product_mismatch",
		},
		{
			name:   "order product mismatch",
			body:   strings.Replace(base, `"order":{"object":"order","id":"ord_1","product":"prod_mail"`, `"order":{"object":"order","id":"ord_1","product":"prod_other"`, 1),
			status: 400, code: "product_mismatch",
		},
		{
			name:   "missing product",
			body:   strings.Replace(strings.Replace(base, `"product":{"id":"prod_mail","object":"product"},`, ``, 1), `"product":"prod_mail"`, `"product":""`, 1),
			status: 400, code: "missing_product_id",
		},
		{
			name:   "non USD currency",
			body:   strings.Replace(base, `"currency":"USD"`, `"currency":"EUR"`, 1),
			status: 400, code: "unsupported_currency",
		},
		{
			name:   "missing amount",
			body:   strings.Replace(base, `"amount":400,`, ``, 1),
			status: 400, code: "missing_amount",
		},
		{
			name:   "invalid amount",
			body:   strings.Replace(base, `"amount":400`, `"amount":"4.00"`, 1),
			status: 400, code: "invalid_amount",
		},
		{
			name:   "invalid order status",
			body:   strings.Replace(base, `"status":"paid"`, `"status":"pending"`, 1),
			status: 400, code: "invalid_order_status",
		},
		{
			name:   "invalid checkout status",
			body:   strings.Replace(base, `"status":"completed"`, `"status":"pending"`, 1),
			status: 400, code: "invalid_checkout_status",
		},
		{
			name:   "missing order object",
			body:   fmt.Sprintf(`{"id":"evt_no_order","eventType":"checkout.completed","object":{"request_id":"%s","metadata":{},"product":{"id":"prod_mail"}}}`, testMailOrderID),
			status: 400, code: "invalid_event",
		},
		{
			name:   "missing event id",
			body:   strings.Replace(base, `"id":"evt_1",`, ``, 1),
			status: 400, code: "invalid_event",
		},
		{
			name:   "missing event type",
			body:   strings.Replace(base, `"eventType":"checkout.completed",`, ``, 1),
			status: 400, code: "invalid_event",
		},
		{
			name:   "missing order id",
			body:   fmt.Sprintf(`{"id":"evt_missing_order","eventType":"checkout.completed","object":{"status":"completed","metadata":{},"product":{"id":"prod_mail"},"order":{"id":"ord_1","product":"prod_mail","amount":400,"currency":"USD","status":"paid"}}}`),
			status: 400, code: "missing_order_id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check(t, []byte(tc.body), tc.status, tc.code)
		})
	}
}

func TestCreemWebhookUsesSafeIdempotencyKeyForUnsafeEventIDs(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	eventID := "evt/with space;drop"
	payload := creemCompletedPayload(testMailOrderID, eventID, "prod_mail", "400", "USD")
	got := p.ParseWebhook(payload, creemSignedRequest("whsec_test", payload, false))
	if !got.OK {
		t.Fatalf("result = %+v", got)
	}
	if !strings.HasPrefix(got.Event.IdempotencyKey, "creem:sha256:") || strings.ContainsAny(got.Event.IdempotencyKey, "/ ;") {
		t.Fatalf("idempotency key = %q", got.Event.IdempotencyKey)
	}
	if got.Event.IdempotencyKey != IdempotencyKey(NameCreem, eventID) {
		t.Fatalf("idempotency key = %q", got.Event.IdempotencyKey)
	}
}
