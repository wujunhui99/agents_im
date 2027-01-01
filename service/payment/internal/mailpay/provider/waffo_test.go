package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testMailOrderID = "mord_0123456789abcdef0123456789abcdef"

func TestWaffoCreateCheckoutSignsRequestAndBody(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	keys := testKeyPair(t)
	var (
		gotMethod, gotPath           string
		gotMerchant, gotTimestamp    string
		gotSignature, gotIdempotency string
		gotContentType               string
		gotBody                      []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotMerchant = r.Header.Get("X-Merchant-Id")
		gotTimestamp = r.Header.Get("X-Timestamp")
		gotSignature = r.Header.Get("X-Signature")
		gotIdempotency = r.Header.Get("X-Idempotency-Key")
		gotContentType = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, `{"data":{"sessionId":"sess_1","checkoutUrl":"https://checkout.waffo.test/1","expiresAt":"2026-01-01T00:00:00.000Z"}}`)
	}))
	defer srv.Close()

	p := newWaffoTestProvider(t, now, srv.URL)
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
	if gotMethod != http.MethodPost || gotPath != "/v1/actions/checkout/create-session" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotMerchant != "MER_test" || gotTimestamp != "1700000000" || !strings.HasPrefix(gotContentType, "application/json") {
		t.Fatalf("headers = merchant %q timestamp %q content-type %q", gotMerchant, gotTimestamp, gotContentType)
	}
	if gotSignature != waffoTestSign(keys.private, http.MethodPost, gotPath, gotTimestamp, gotBody) {
		t.Fatal("X-Signature did not match the documented canonical signature")
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("MER_test:%s:%s:%d", gotPath, string(gotBody), now.Unix()/60)))
	if gotIdempotency != hex.EncodeToString(digest[:]) {
		t.Fatalf("X-Idempotency-Key = %q", gotIdempotency)
	}

	var body map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(gotBody)))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if body["productId"] != "PROD_mail" || body["currency"] != "USD" || body["successUrl"] != successURL ||
		body["orderMerchantExternalId"] != testMailOrderID || body["buyerEmail"] != "buyer@example.test" {
		t.Fatalf("checkout body = %+v", body)
	}
	snapshot, _ := body["priceSnapshot"].(map[string]any)
	if snapshot["amount"] != "4.00" || snapshot["taxCategory"] != "digital_goods" {
		t.Fatalf("priceSnapshot = %+v", snapshot)
	}
	metadata, _ := body["metadata"].(map[string]any)
	if metadata["mail_order_id"] != testMailOrderID || metadata["agent_id"] != "agt_1" || metadata["quantity"] != "20" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if _, hasOwner := metadata["owner_account_id"]; hasOwner {
		t.Fatalf("legacy checkout metadata must not include an empty owner_account_id: %+v", metadata)
	}
	if _, hasTopup := metadata["topup_id"]; hasTopup {
		t.Fatalf("mailpay metadata must not depend on topup_id: %+v", metadata)
	}
	if result.CheckoutURL != "https://checkout.waffo.test/1" || result.SessionID != "sess_1" {
		t.Fatalf("result = %+v", result)
	}
	if result.ExpiresAt == nil || !result.ExpiresAt.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expiresAt = %v", result.ExpiresAt)
	}
}

func TestWaffoCreateCheckoutOwnerOnlyMetadata(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, `{"data":{"sessionId":"sess_owner_1","checkoutUrl":"https://checkout.waffo.test/owner","expiresAt":"2026-01-01T00:00:00.000Z"}}`)
	}))
	defer srv.Close()
	p := newWaffoTestProvider(t, now, srv.URL)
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
	var body map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(gotBody)))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	metadata, _ := body["metadata"].(map[string]any)
	if metadata["mail_order_id"] != testMailOrderID || metadata["owner_account_id"] != "hum_owner_1" || metadata["quantity"] != "20" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if _, hasAgent := metadata["agent_id"]; hasAgent {
		t.Fatalf("owner-only checkout metadata must omit agent_id: %+v", metadata)
	}
}

func TestWaffoCreateCheckoutHandlesErrorsAndMalformedResponses(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	in := CheckoutRequest{
		OrderID: testMailOrderID, AgentID: "agt_1", Quantity: 20, AmountCents: 400, Currency: "USD",
		SuccessURL: "https://mail.agtim.io/billing/success?order=" + testMailOrderID,
	}
	t.Run("errors envelope", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"errors":[{"message":"product not found"}]}`)
		}))
		defer srv.Close()
		p := newWaffoTestProvider(t, now, srv.URL)
		_, err := p.CreateCheckout(context.Background(), in)
		if err == nil || !strings.Contains(err.Error(), "product not found") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing checkoutUrl", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"sessionId":"sess_1"}}`)
		}))
		defer srv.Close()
		p := newWaffoTestProvider(t, now, srv.URL)
		if _, err := p.CreateCheckout(context.Background(), in); err == nil {
			t.Fatal("missing checkoutUrl must fail")
		}
	})
	t.Run("non-2xx without envelope", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
		}))
		defer srv.Close()
		p := newWaffoTestProvider(t, now, srv.URL)
		if _, err := p.CreateCheckout(context.Background(), in); err == nil {
			t.Fatal("non-2xx must fail")
		}
	})
	t.Run("invalid expiresAt", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"checkoutUrl":"https://checkout.waffo.test/1","expiresAt":"not-a-time"}}`)
		}))
		defer srv.Close()
		p := newWaffoTestProvider(t, now, srv.URL)
		if _, err := p.CreateCheckout(context.Background(), in); err == nil {
			t.Fatal("invalid expiresAt must fail")
		}
	})
}

func TestWaffoConfigValidation(t *testing.T) {
	keys := testKeyPair(t)
	base := WaffoOptions{
		MerchantID:       "merchant-secret-value",
		PrivateKey:       keys.privatePEM,
		StoreID:          "store-secret-value",
		ProductID:        "product-secret-value",
		WebhookEnv:       "test",
		WebhookPublicKey: keys.publicPEM,
	}
	t.Run("missing required names variables only", func(t *testing.T) {
		_, err := NewWaffo(WaffoOptions{MerchantID: "merchant-secret-value", StoreID: "store-secret-value", ProductID: "product-secret-value"})
		if err == nil || !IsConfigError(err) {
			t.Fatalf("err = %v", err)
		}
		message := err.Error()
		for _, name := range []string{"MAILPAY_WAFFO_PRIVATE_KEY", "MAILPAY_WAFFO_WEBHOOK_ENV"} {
			if !strings.Contains(message, name) {
				t.Fatalf("error %q must name %s", message, name)
			}
		}
		for _, secret := range []string{"merchant-secret-value", "store-secret-value", "product-secret-value"} {
			if strings.Contains(message, secret) {
				t.Fatalf("error leaked configured value %q: %s", secret, message)
			}
		}
	})
	t.Run("webhook env must be explicit prod or test", func(t *testing.T) {
		for _, env := range []string{"", "uat", "production"} {
			opts := base
			opts.WebhookEnv = env
			if _, err := NewWaffo(opts); err == nil || !IsConfigError(err) {
				t.Fatalf("env %q must fail with a config error, got %v", env, err)
			}
		}
		for _, env := range []string{"test", "prod", "PROD"} {
			opts := base
			opts.WebhookEnv = env
			if _, err := NewWaffo(opts); err != nil {
				t.Fatalf("env %q: %v", env, err)
			}
		}
	})
	t.Run("production API base is allowed and non-https non-loopback is rejected", func(t *testing.T) {
		opts := base
		opts.APIBaseURL = "https://api.waffo.ai"
		if _, err := NewWaffo(opts); err != nil {
			t.Fatalf("production base: %v", err)
		}
		opts.APIBaseURL = "http://api.waffo.ai"
		if _, err := NewWaffo(opts); err == nil {
			t.Fatal("plain http non-loopback base must be rejected")
		}
	})
	t.Run("invalid private key does not echo its value", func(t *testing.T) {
		opts := base
		opts.PrivateKey = "super-secret-not-a-key"
		_, err := NewWaffo(opts)
		if err == nil || !IsConfigError(err) {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "super-secret-not-a-key") {
			t.Fatalf("error leaked private key material: %v", err)
		}
	})
	t.Run("invalid webhook public key fails", func(t *testing.T) {
		opts := base
		opts.WebhookPublicKey = "not-a-public-key"
		if _, err := NewWaffo(opts); err == nil || !IsConfigError(err) {
			t.Fatalf("err = %v", err)
		}
	})
}

func signedWaffoWebhook(t *testing.T, p *Waffo, keys testRSAKeyPair, now time.Time, payload []byte) WebhookResult {
	t.Helper()
	timestamp := strconv.FormatInt(now.UnixMilli(), 10)
	return p.ParseWebhook(payload, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.private, timestamp, payload)}})
}

func waffoCompletedPayload(orderID, eventID, chargedAmount, currency string) []byte {
	return []byte(fmt.Sprintf(`{"id":"PAY_1","eventId":"%s","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","orderStatus":"completed","buyerEmail":"buyer@example.test","currency":"%s","chargedAmount":"%s","amount":"%s","paymentId":"PAY_1","paymentStatus":"succeeded","orderMetadata":{"mail_order_id":"%s","agent_id":"agt_1","quantity":"20"},"orderMerchantExternalId":"%s"}}`,
		eventID, currency, chargedAmount, chargedAmount, orderID, orderID))
}

func TestWaffoWebhookVerifiesAndParsesOrderCompleted(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPair(t)
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")
	payload := waffoCompletedPayload(testMailOrderID, "evt_1", "4.00", "USD")
	res := signedWaffoWebhook(t, p, keys, now, payload)
	if !res.OK || res.Ignored {
		t.Fatalf("result = %+v", res)
	}
	event := res.Event
	if event.Provider != NameWaffo || event.EventType != "order.completed" || event.EventID != "evt_1" ||
		event.DedupeKey != "waffo:order.completed:evt_1" || event.IdempotencyKey != "waffo:evt_1" ||
		event.OrderID != testMailOrderID || event.OwnerAccountID != "" || event.AgentID != "agt_1" || event.Quantity != 20 ||
		event.ProviderOrderID != "ORD_1" || event.ProviderPaymentID != "PAY_1" ||
		event.Currency != "USD" || event.AmountCents == nil || *event.AmountCents != 400 {
		t.Fatalf("event = %+v", event)
	}

	// Tampered body fails signature verification.
	tampered := []byte(strings.Replace(string(payload), `"4.00"`, `"4.01"`, 1))
	timestamp := strconv.FormatInt(now.UnixMilli(), 10)
	headers := http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.private, timestamp, payload)}}
	if bad := p.ParseWebhook(tampered, headers); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("tampered = %+v", bad)
	}
	// Stale timestamps are rejected (5 minute tolerance).
	staleTimestamp := strconv.FormatInt(now.Add(-6*time.Minute).UnixMilli(), 10)
	staleHeaders := http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.private, staleTimestamp, payload)}}
	if bad := p.ParseWebhook(payload, staleHeaders); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("stale = %+v", bad)
	}
	// Missing signature.
	if bad := p.ParseWebhook(payload, http.Header{}); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "missing_signature" {
		t.Fatalf("missing signature = %+v", bad)
	}
	// Wrong store and wrong mode are forbidden after the signature is valid.
	for name, wrong := range map[string]string{
		"store": strings.Replace(string(payload), `"storeId":"STO_1"`, `"storeId":"STO_2"`, 1),
		"mode":  strings.Replace(string(payload), `"mode":"test"`, `"mode":"prod"`, 1),
	} {
		bad := signedWaffoWebhook(t, p, keys, now, []byte(wrong))
		if bad.OK || bad.Status != http.StatusForbidden || bad.Error != "store_or_mode_mismatch" {
			t.Fatalf("%s mismatch = %+v", name, bad)
		}
	}
	// Unknown events are acknowledged and ignored.
	unknown := []byte(`{"eventId":"evt_unknown","eventType":"refund.succeeded","storeId":"STO_1","mode":"test","data":{}}`)
	if got := signedWaffoWebhook(t, p, keys, now, unknown); !got.OK || !got.Ignored {
		t.Fatalf("unknown event = %+v", got)
	}
	// Malformed JSON after a valid signature is a bad request.
	malformed := []byte(`{"eventId":`)
	if got := signedWaffoWebhook(t, p, keys, now, malformed); got.OK || got.Status != http.StatusBadRequest || got.Error != "invalid_json" {
		t.Fatalf("malformed = %+v", got)
	}
}

func TestWaffoWebhookParsesOwnerMetadata(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPair(t)
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")
	payload := []byte(fmt.Sprintf(`{"id":"PAY_1","eventId":"evt_owner_1","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","orderStatus":"completed","currency":"USD","chargedAmount":"4.00","paymentId":"PAY_1","paymentStatus":"succeeded","orderMetadata":{"mail_order_id":"%s","owner_account_id":"hum_owner_1","quantity":"20"},"orderMerchantExternalId":"%s"}}`, testMailOrderID, testMailOrderID))
	res := signedWaffoWebhook(t, p, keys, now, payload)
	if !res.OK || res.Ignored {
		t.Fatalf("result = %+v", res)
	}
	if res.Event.OwnerAccountID != "hum_owner_1" || res.Event.AgentID != "" || res.Event.OrderID != testMailOrderID {
		t.Fatalf("event = %+v", res.Event)
	}
}

func TestWaffoWebhookAmountFallbackAndRejections(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPair(t)
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")

	// chargedAmount omitted: deprecated amount is the documented fallback.
	fallback := []byte(fmt.Sprintf(`{"eventId":"evt_fallback","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","amount":"4.00","orderMetadata":{"mail_order_id":"%s","agent_id":"agt_1","quantity":"20"}}}`, testMailOrderID))
	res := signedWaffoWebhook(t, p, keys, now, fallback)
	if !res.OK || res.Event.AmountCents == nil || *res.Event.AmountCents != 400 {
		t.Fatalf("amount fallback = %+v", res)
	}

	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{
			name:   "missing amount",
			body:   fmt.Sprintf(`{"eventId":"e1","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "missing_amount",
		},
		{
			name:   "invalid amount",
			body:   fmt.Sprintf(`{"eventId":"e2","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.001","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "invalid_amount",
		},
		{
			name:   "non USD currency",
			body:   fmt.Sprintf(`{"eventId":"e3","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"EUR","chargedAmount":"4.00","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "unsupported_currency",
		},
		{
			name:   "missing currency",
			body:   fmt.Sprintf(`{"eventId":"e4","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","chargedAmount":"4.00","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "missing_currency",
		},
		{
			name:   "order id mismatch",
			body:   fmt.Sprintf(`{"eventId":"e5","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.00","orderMerchantExternalId":"mord_other","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "order_id_mismatch",
		},
		{
			name:   "missing order id",
			body:   `{"eventId":"e6","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.00","orderMetadata":{}}}`,
			status: 400, code: "missing_order_id",
		},
		{
			name:   "missing provider order id",
			body:   fmt.Sprintf(`{"eventId":"e7","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"currency":"USD","chargedAmount":"4.00","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "missing_provider_order_id",
		},
		{
			name:   "payment not succeeded",
			body:   fmt.Sprintf(`{"eventId":"e8","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.00","paymentStatus":"failed","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "invalid_payment_status",
		},
		{
			name:   "order not completed",
			body:   fmt.Sprintf(`{"eventId":"e9","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.00","orderStatus":"pending","orderMetadata":{"mail_order_id":"%s"}}}`, testMailOrderID),
			status: 400, code: "invalid_order_status",
		},
		{
			name:   "invalid metadata quantity",
			body:   fmt.Sprintf(`{"eventId":"e10","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","currency":"USD","chargedAmount":"4.00","orderMetadata":{"mail_order_id":"%s","quantity":"many"}}}`, testMailOrderID),
			status: 400, code: "invalid_quantity",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := signedWaffoWebhook(t, p, keys, now, []byte(tc.body))
			if got.OK || got.Status != tc.status || got.Error != tc.code {
				t.Fatalf("result = %+v", got)
			}
		})
	}
}

func TestWaffoWebhookUsesSafeIdempotencyKeyForUnsafeEventIDs(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPair(t)
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")
	eventID := "evt/with space;drop"
	payload := waffoCompletedPayload(testMailOrderID, eventID, "4.00", "USD")
	res := signedWaffoWebhook(t, p, keys, now, payload)
	if !res.OK {
		t.Fatalf("result = %+v", res)
	}
	if res.Event.IdempotencyKey != IdempotencyKey(NameWaffo, eventID) {
		t.Fatalf("idempotency key = %q", res.Event.IdempotencyKey)
	}
	if !strings.HasPrefix(res.Event.IdempotencyKey, "waffo:sha256:") || strings.ContainsAny(res.Event.IdempotencyKey, "/ ;") {
		t.Fatalf("unsafe idempotency key = %q", res.Event.IdempotencyKey)
	}
}

func TestIdempotencyKeySelection(t *testing.T) {
	if got := IdempotencyKey(NameWaffo, "evt_1"); got != "waffo:evt_1" {
		t.Fatalf("safe key = %q", got)
	}
	if got := IdempotencyKey(NameCreem, "evt-2.a"); got != "creem:evt-2.a" {
		t.Fatalf("safe key = %q", got)
	}
	unsafe := "evt/" + strings.Repeat("x", 200)
	got := IdempotencyKey(NameWaffo, unsafe)
	sum := sha256.Sum256([]byte(unsafe))
	if got != "waffo:sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("hashed key = %q", got)
	}
	if got != IdempotencyKey(NameWaffo, unsafe) {
		t.Fatal("hashed key must be deterministic")
	}
	if IdempotencyKey(NameWaffo, unsafe) == IdempotencyKey(NameCreem, unsafe) {
		t.Fatal("providers must not share idempotency keys")
	}
}

func TestUSDDisplayAmountParsing(t *testing.T) {
	valid := map[string]int64{
		"4.00": 400, "0.2": 20, "12": 1200, "0.00": 0, "2000.00": 200000,
	}
	for input, expected := range valid {
		got, ok := parseUSDDisplayCents(input)
		if !ok || got != expected {
			t.Fatalf("parseUSDDisplayCents(%q) = %d, %v; want %d", input, got, ok, expected)
		}
	}
	invalid := []string{"", "-1", "+1", "4.001", "4.", ".50", "04.00", "1e2", "4,00", " 4.00 "}
	for _, input := range invalid {
		if input == " 4.00 " {
			// Surrounding whitespace is trimmed intentionally.
			if got, ok := parseUSDDisplayCents(input); !ok || got != 400 {
				t.Fatalf("trimmed parse(%q) = %d, %v", input, got, ok)
			}
			continue
		}
		if _, ok := parseUSDDisplayCents(input); ok {
			t.Fatalf("parseUSDDisplayCents(%q) must fail", input)
		}
	}
	if FormatUSD(400) != "4.00" || FormatUSD(5) != "0.05" || FormatUSD(0) != "0.00" {
		t.Fatal("FormatUSD output is not two-decimal USD")
	}
}
