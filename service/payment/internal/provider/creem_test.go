package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func creemTestSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func newCreemTestProvider(t *testing.T, server *httptest.Server) *Creem {
	t.Helper()
	p, err := NewCreem(CreemOptions{
		APIKey: "creem_test_key", WebhookSecret: "whsec_test",
		ProductID: "prod_topup", StarterProductID: "prod_starter", ProProductID: "prod_pro",
		APIBaseURL: "https://test-api.creem.io", HTTPClient: testHTTPClient(t, server.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreemTopupCheckoutUsesCustomPriceAndTestAPI(t *testing.T) {
	var got map[string]any
	var apiKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/checkouts" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		apiKey = r.Header.Get("x-api-key")
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = io.WriteString(w, `{"id":"chk_1","checkout_url":"https://checkout.test/1","expires_at":"2026-12-31T00:00:00.000Z"}`)
	}))
	defer srv.Close()
	p := newCreemTestProvider(t, srv)
	result, err := p.CreateTopupCheckout(context.Background(), CheckoutInput{
		ID: "topup_1", BuyerEmail: "buyer@example.test", SuccessURL: "https://uat.agtim.xyz/me/credit",
		AmountCents: 1050, AmountUSD: "10.50",
		Metadata: map[string]string{"topup_id": "topup_1", "credit_amount": "2100"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != "creem_test_key" {
		t.Fatalf("api key header = %q", apiKey)
	}
	if got["request_id"] != "topup_1" || got["product_id"] != "prod_topup" || got["units"].(float64) != 1 {
		t.Fatalf("checkout body = %+v", got)
	}
	if got["custom_price"].(float64) != 1050 {
		t.Fatalf("custom_price = %v", got["custom_price"])
	}
	customer, _ := got["customer"].(map[string]any)
	if customer["email"] != "buyer@example.test" {
		t.Fatalf("customer = %+v", customer)
	}
	if result.CheckoutURL != "https://checkout.test/1" || result.SessionID != "chk_1" || result.ExpiresAt == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCreemSubscriptionCheckoutUsesPlanProductAndNoCustomPrice(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"chk_sub","checkout_url":"https://checkout.test/sub"}`)
	}))
	defer srv.Close()
	// Use a client whose RoundTripper records the body via a wrapper server is
	// unnecessary: replace handler to decode.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"id":"chk_sub","checkout_url":"https://checkout.test/sub"}`)
	}))
	defer srv2.Close()
	p, err := NewCreem(CreemOptions{
		APIKey: "creem_test_key", ProductID: "prod_topup",
		StarterProductID: "prod_starter", ProProductID: "prod_pro",
		HTTPClient: testHTTPClient(t, srv2.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.CreateSubscriptionCheckout(context.Background(), CheckoutInput{
		ID: "sub_1", Plan: "pro", BuyerEmail: "b@example.test", SuccessURL: "https://uat.agtim.xyz/me/credit",
		Metadata: map[string]string{"plan": "pro"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["product_id"] != "prod_pro" {
		t.Fatalf("plan product = %v", got["product_id"])
	}
	if _, exists := got["custom_price"]; exists {
		t.Fatalf("subscription must not send custom_price: %+v", got)
	}
	if result.SessionID != "chk_sub" || result.CheckoutURL != "https://checkout.test/sub" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCreemRejectsNonTestBaseURL(t *testing.T) {
	if _, err := NewCreem(CreemOptions{APIKey: "k", APIBaseURL: "https://api.creem.io"}); err == nil {
		t.Fatal("live Creem base URL must be rejected")
	}
	if _, err := NewCreem(CreemOptions{APIKey: "k", APIBaseURL: "http://test-api.creem.io"}); err == nil {
		t.Fatal("non-HTTPS Creem base URL must be rejected")
	}
	if _, err := NewCreem(CreemOptions{APIKey: ""}); err == nil {
		t.Fatal("missing API key must fail")
	}
}

func TestCreemWebhookCheckoutCompletedVerifiesHMAC(t *testing.T) {
	p, err := NewCreem(CreemOptions{APIKey: "k", WebhookSecret: "whsec_test"})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"id":"evt_1","eventType":"checkout.completed","object":{"metadata":{"topup_id":"topup_1"},"order":{"id":"ord_1","transaction":"tr_1"}}}`)
	headers := http.Header{"Creem-Signature": []string{"sha256=" + creemTestSign("whsec_test", body)}}
	res := p.VerifyAndParseWebhook(body, headers)
	if !res.OK || res.Event.Type != EventTopupCompleted || res.Event.TopupID != "topup_1" ||
		res.Event.OrderID != "ord_1" || res.Event.PaymentID != "tr_1" ||
		res.Event.DedupeKey != "creem:evt_1" || res.Event.Reason != "creem:ord_1" {
		t.Fatalf("parsed = %+v", res)
	}
	if bad := p.VerifyAndParseWebhook(body, http.Header{"Creem-Signature": []string{strings.Repeat("0", 64)}}); bad.OK || bad.Status != 401 || bad.Error != "invalid_signature" {
		t.Fatalf("invalid signature = %+v", bad)
	}
	if missing := p.VerifyAndParseWebhook(body, http.Header{}); missing.OK || missing.Error != "missing_signature" {
		t.Fatalf("missing signature = %+v", missing)
	}
	noSecret, _ := NewCreem(CreemOptions{APIKey: "k"})
	if got := noSecret.VerifyAndParseWebhook(body, headers); got.Status != 503 || got.Error != "creem_webhook_secret_missing" {
		t.Fatalf("missing secret = %+v", got)
	}
}

func TestCreemWebhookSubscriptionPaidUsesPeriodEndAndMetadata(t *testing.T) {
	p, _ := NewCreem(CreemOptions{APIKey: "k", WebhookSecret: "whsec_test"})
	body := []byte(`{"id":"evt_sub","eventType":"subscription.paid","object":{"id":"sub_obj","metadata":{"buyer_identity":"hum_1","credit_amount":"4000","subscription_id":"sub_1","environment":"uat"},"current_period_end_date":"2026-05-01T12:30:00.000Z","last_transaction_id":"tx_1"}}`)
	headers := http.Header{"Creem-Signature": []string{creemTestSign("whsec_test", body)}}
	res := p.VerifyAndParseWebhook(body, headers)
	if !res.OK || res.Event.Type != EventSubscriptionGrant {
		t.Fatalf("parsed = %+v", res)
	}
	e := res.Event
	if e.OwnerID != "hum_1" || e.Points != "4000" || e.Environment != EnvUAT ||
		e.ExpiresAt != "2026-05-01T12:30:00.000Z" || e.PaymentID != "tx_1" || e.TopupID != "sub_1" ||
		e.OrderID != "sub_obj" || e.Reason != "creem-sub:sub_obj" {
		t.Fatalf("event = %+v", e)
	}

	// Fallback to last_transaction.period_end in milliseconds.
	body2 := []byte(`{"id":"evt_sub2","eventType":"subscription.paid","object":{"id":"sub_obj2","metadata":{"referenceId":"hum_2","credits":"12000","topup_id":"sub_2","environment":"uat"},"last_transaction":{"id":"tx_2","period_end":1770000000000}}}`)
	res2 := p.VerifyAndParseWebhook(body2, http.Header{"Creem-Signature": []string{creemTestSign("whsec_test", body2)}})
	if !res2.OK || res2.Event.ExpiresAt == "" || res2.Event.OwnerID != "hum_2" || res2.Event.Points != "12000" {
		t.Fatalf("fallback parsed = %+v", res2)
	}

	// Unrelated event types are acknowledged but ignored.
	body3 := []byte(`{"id":"evt_x","eventType":"refund.created","object":{}}`)
	res3 := p.VerifyAndParseWebhook(body3, http.Header{"Creem-Signature": []string{creemTestSign("whsec_test", body3)}})
	if !res3.OK || res3.Event.Type != EventIgnored || res3.Event.DedupeKey != "creem:evt_x" {
		t.Fatalf("ignored = %+v", res3)
	}
}
