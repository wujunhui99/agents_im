package provider

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func waffoTestSign(priv *rsa.PrivateKey, method, path, timestamp string, body []byte) string {
	bodyHash := sha256.Sum256(body)
	canonical := method + "\n" + path + "\n" + timestamp + "\n" + base64.StdEncoding.EncodeToString(bodyHash[:])
	digest := sha256.Sum256([]byte(canonical))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	return base64.StdEncoding.EncodeToString(sig)
}

func newWaffoTestProvider(t *testing.T, now time.Time, baseURL string) *Waffo {
	t.Helper()
	keys := testKeyPairOnce()
	p, err := NewWaffo(WaffoOptions{
		MerchantID: "MER_test", PrivateKey: testPrivateKeyPEM(t, keys.priv),
		StoreID: "STO_1", ProductID: "PROD_topup", StarterProductID: "PROD_starter", ProProductID: "PROD_pro",
		WebhookEnv: "test", WebhookPublicKey: testPublicKeyPEM(t, keys.pub),
		BaseURL: baseURL, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWaffoTopupCheckoutSignsCanonicalRequestAndBody(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	keys := testKeyPairOnce()
	var gotBody []byte
	var gotPath, gotTimestamp, gotSignature, gotIdempotency, gotMerchant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		gotTimestamp = r.Header.Get("X-Timestamp")
		gotSignature = r.Header.Get("X-Signature")
		gotIdempotency = r.Header.Get("X-Idempotency-Key")
		gotMerchant = r.Header.Get("X-Merchant-Id")
		_, _ = io.WriteString(w, `{"data":{"sessionId":"sess_1","checkoutUrl":"https://waffo.test/c/1","expiresAt":"2026-01-01T00:00:00.000Z"}}`)
	}))
	defer srv.Close()
	p := newWaffoTestProvider(t, now, srv.URL)
	result, err := p.CreateTopupCheckout(context.Background(), CheckoutInput{
		ID: "topup_1", BuyerEmail: "buyer@example.test", SuccessURL: "https://uat.agtim.xyz/me/credit",
		ExpiresInSeconds: 7200, AmountUSD: "5.00",
		Metadata: map[string]string{"topup_id": "topup_1", "credit_amount": "1000"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/actions/checkout/create-session" || gotMerchant != "MER_test" || gotTimestamp != "1700000000" {
		t.Fatalf("headers/path = %q %q %q", gotPath, gotMerchant, gotTimestamp)
	}
	expectedSig := waffoTestSign(keys.priv, "POST", gotPath, gotTimestamp, gotBody)
	if gotSignature != expectedSig {
		t.Fatalf("X-Signature mismatch")
	}
	digest := sha256.Sum256([]byte("MER_test:" + gotPath + ":" + string(gotBody) + ":" + strconv.FormatInt(1700000000/60, 10)))
	if gotIdempotency != hex.EncodeToString(digest[:]) {
		t.Fatalf("X-Idempotency-Key mismatch: %s", gotIdempotency)
	}
	var body map[string]any
	_ = json.Unmarshal(gotBody, &body)
	if body["productId"] != "PROD_topup" || body["currency"] != "USD" || body["successUrl"] != "https://uat.agtim.xyz/me/credit" {
		t.Fatalf("body = %+v", body)
	}
	snapshot, _ := body["priceSnapshot"].(map[string]any)
	if snapshot["amount"] != "5.00" || snapshot["taxCategory"] != "digital_goods" {
		t.Fatalf("priceSnapshot = %+v", snapshot)
	}
	if _, has := body["buyerIdentity"]; has {
		t.Fatalf("anonymous top-up must not send buyerIdentity: %+v", body)
	}
	if result.SessionID != "sess_1" || result.CheckoutURL != "https://waffo.test/c/1" || result.ExpiresAt == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestWaffoSubscriptionIssuesTokenThenSessionAndAppendsTokenFragment(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	var tokenBody, sessionBody map[string]any
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/v1/actions/auth/issue-session-token":
			_ = json.Unmarshal(raw, &tokenBody)
			_, _ = io.WriteString(w, `{"data":{"token":"tok_abc","expiresAt":"2026-01-01T00:00:00.000Z"}}`)
		case "/v1/actions/checkout/create-session":
			_ = json.Unmarshal(raw, &sessionBody)
			_, _ = io.WriteString(w, `{"data":{"sessionId":"sess_sub","checkoutUrl":"https://waffo.test/sub","expiresAt":"2026-01-01T00:00:00.000Z"}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	p := newWaffoTestProvider(t, now, srv.URL)
	result, err := p.CreateSubscriptionCheckout(context.Background(), CheckoutInput{
		ID: "sub_1", Plan: "starter", BuyerIdentity: "hum_1", BuyerEmail: "b@example.test",
		SuccessURL: "https://uat.agtim.xyz/me/credit", ExpiresInSeconds: 7200,
		Metadata: map[string]string{"subscription_id": "sub_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0] != "/v1/actions/auth/issue-session-token" || paths[1] != "/v1/actions/checkout/create-session" {
		t.Fatalf("paths = %v", paths)
	}
	if tokenBody["productId"] != "PROD_starter" || tokenBody["buyerIdentity"] != "hum_1" {
		t.Fatalf("token body = %+v", tokenBody)
	}
	if sessionBody["productId"] != "PROD_starter" || sessionBody["buyerEmail"] != "b@example.test" {
		t.Fatalf("session body = %+v", sessionBody)
	}
	if _, has := sessionBody["buyerIdentity"]; has {
		t.Fatalf("session body must not include buyerIdentity: %+v", sessionBody)
	}
	if _, has := sessionBody["priceSnapshot"]; has {
		t.Fatalf("subscription must not include priceSnapshot: %+v", sessionBody)
	}
	if result.CheckoutURL != "https://waffo.test/sub#token=tok_abc" || result.SessionID != "sess_sub" {
		t.Fatalf("result = %+v", result)
	}
}

func signWaffoWebhook(priv *rsa.PrivateKey, t string, payload []byte) string {
	digest := sha256.Sum256([]byte(t + "." + string(payload)))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	return "t=" + t + ",v1=" + base64.StdEncoding.EncodeToString(sig)
}

func TestWaffoWebhookVerifiesSignatureStoreModeAndParsesEvents(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPairOnce()
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")
	tStr := strconv.FormatInt(now.UnixMilli(), 10)

	payload := []byte(`{"id":"del_1","eventId":"evt_1","eventType":"order.completed","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_1","paymentId":"PAY_1","orderMetadata":{"topup_id":"topup_1"}}}`)
	headers := http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, tStr, payload)}}
	res := p.VerifyAndParseWebhook(payload, headers)
	if !res.OK || res.Event.Type != EventTopupCompleted || res.Event.TopupID != "topup_1" ||
		res.Event.OrderID != "ORD_1" || res.Event.PaymentID != "PAY_1" || res.Event.DedupeKey != "order.completed:evt_1" ||
		res.Event.Reason != "waffo:ORD_1" {
		t.Fatalf("order.completed = %+v", res)
	}

	// Tampered body fails verification.
	tampered := []byte(strings.Replace(string(payload), "topup_1", "topup_2", 1))
	if bad := p.VerifyAndParseWebhook(tampered, headers); bad.OK || bad.Status != 401 || bad.Error != "invalid_signature" {
		t.Fatalf("tampered = %+v", bad)
	}
	// Stale timestamp is rejected (5 minute tolerance).
	staleT := strconv.FormatInt(now.Add(-6*time.Minute).UnixMilli(), 10)
	if bad := p.VerifyAndParseWebhook(payload, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, staleT, payload)}}); bad.OK || bad.Error != "invalid_signature" {
		t.Fatalf("stale = %+v", bad)
	}
	// Wrong store/mode fails after a valid signature.
	mismatch := []byte(`{"id":"d","eventId":"e2","eventType":"order.completed","storeId":"STO_OTHER","mode":"test","data":{}}`)
	if bad := p.VerifyAndParseWebhook(mismatch, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, tStr, mismatch)}}); bad.OK || bad.Status != 403 || bad.Error != "store_or_mode_mismatch" {
		t.Fatalf("store mismatch = %+v", bad)
	}
	// Missing signature.
	if bad := p.VerifyAndParseWebhook(payload, http.Header{}); bad.OK || bad.Error != "missing_signature" {
		t.Fatalf("missing signature = %+v", bad)
	}

	sub := []byte(`{"id":"d2","eventId":"evt_sub","eventType":"subscription.activated","storeId":"STO_1","mode":"test","data":{"orderId":"ORD_S","paymentId":"PAY_S","merchantProvidedBuyerIdentity":"hum_9","orderMetadata":{"credits":"4000","subscription_id":"sub_1","environment":"uat"},"currentPeriodEnd":"2026-05-01"}}`)
	res2 := p.VerifyAndParseWebhook(sub, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, tStr, sub)}})
	if !res2.OK || res2.Event.Type != EventSubscriptionGrant || res2.Event.OwnerID != "hum_9" ||
		res2.Event.Points != "4000" || res2.Event.ExpiresAt != "2026-05-01T23:59:59.999Z" ||
		res2.Event.Environment != EnvUAT || res2.Event.TopupID != "sub_1" || res2.Event.OrderID != "ORD_S" {
		t.Fatalf("subscription.activated = %+v", res2)
	}
	if res2.Event.Reason != "waffo-sub:ORD_S" || res2.Event.DedupeKey != "subscription.activated:evt_sub" {
		t.Fatalf("subscription ids = %+v", res2.Event)
	}

	ignored := []byte(`{"id":"d3","eventId":"evt_x","eventType":"subscription.canceling","storeId":"STO_1","mode":"test","data":{}}`)
	res3 := p.VerifyAndParseWebhook(ignored, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, tStr, ignored)}})
	if !res3.OK || res3.Event.Type != EventIgnored {
		t.Fatalf("ignored = %+v", res3)
	}
}

func TestWaffoWebhookEventIDFallbackAndDateInvalid(t *testing.T) {
	now := time.Unix(1700000100, 0).UTC()
	keys := testKeyPairOnce()
	p := newWaffoTestProvider(t, now, "https://api.waffo.ai")
	tStr := strconv.FormatInt(now.UnixMilli(), 10)
	payload := []byte(`{"id":"d","eventId":"evt_bad_date","eventType":"subscription.payment_succeeded","storeId":"STO_1","mode":"test","data":{"merchantProvidedBuyerIdentity":"hum_1","orderMetadata":{"credits":"4000"},"currentPeriodEnd":"not-a-date"}}`)
	res := p.VerifyAndParseWebhook(payload, http.Header{"X-Waffo-Signature": []string{signWaffoWebhook(keys.priv, tStr, payload)}})
	if res.OK || res.Error != "invalid_current_period_end" {
		t.Fatalf("bad date = %+v", res)
	}
}
