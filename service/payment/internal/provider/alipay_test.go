package provider

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func testAlipayCanonical(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key, value := range params {
		if key == "sign" || key == "sign_type" || value == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+params[key])
	}
	return strings.Join(parts, "&")
}

func signAlipayTestParams(t *testing.T, params map[string]string, priv *rsa.PrivateKey) {
	t.Helper()
	digest := sha256.Sum256([]byte(testAlipayCanonical(params)))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	params["sign"] = base64.StdEncoding.EncodeToString(sig)
}

func verifyAlipayTestParams(t *testing.T, params map[string]string, pub *rsa.PublicKey) bool {
	t.Helper()
	sig, err := base64.StdEncoding.DecodeString(params["sign"])
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(testAlipayCanonical(params)))
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil
}

func newAlipayTestProvider(t *testing.T, now time.Time, client *http.Client) *Alipay {
	t.Helper()
	app := testKeyPairOnce()
	alipayKeys := secondKeys
	p, err := NewAlipay(AlipayOptions{
		AppID: "2021000000000001", SellerID: "2088000000000001",
		AppPrivateKey: testPrivateKeyPEM(t, app.priv), AlipayPublicKey: testPublicKeyPEM(t, alipayKeys.pub),
		NotifyURL: "https://uat.agtim.xyz/payment-api/api/payments/webhook/alipay",
		ReturnURL: "https://uat.agtim.xyz/me/credit", Subject: "Agents IM credits",
		PayPageBasePath: "/payment-api", HTTPClient: client, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAlipayTopupIsCNYOneTimeAndRendersAutoSubmitPOSTForm(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	p := newAlipayTestProvider(t, now, nil)
	if p.Currency() != "CNY" || p.SupportsSubscription() {
		t.Fatalf("alipay metadata wrong: currency=%s supportsSub=%v", p.Currency(), p.SupportsSubscription())
	}
	result, err := p.CreateTopupCheckout(context.Background(), CheckoutInput{ID: "topup_1", AmountCNY: "6.70", ExpiresInSeconds: 7200})
	if err != nil {
		t.Fatal(err)
	}
	if result.CheckoutURL != "/payment-api/api/payments/alipay/pay/topup_1" {
		t.Fatalf("checkout url = %q", result.CheckoutURL)
	}
	form, err := p.BuildTopupPaymentForm(CheckoutInput{ID: "topup_1", AmountCNY: "6.70", ExpiresInSeconds: 7200})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(form, "method=\"post\"") || !strings.Contains(form, ".submit()") {
		t.Fatalf("form is not auto-submitting POST: %s", form)
	}
	action := regexp.MustCompile(`action="([^"]+)"`).FindStringSubmatch(form)
	if len(action) != 2 || html.UnescapeString(action[1]) != "https://openapi-sandbox.dl.alipaydev.com/gateway.do" {
		t.Fatalf("form action = %v", action)
	}
	inputRe := regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
	params := map[string]string{}
	for _, match := range inputRe.FindAllStringSubmatch(form, -1) {
		params[html.UnescapeString(match[1])] = html.UnescapeString(match[2])
	}
	if params["method"] != "alipay.trade.page.pay" || params["sign_type"] != "RSA2" ||
		params["app_id"] != "2021000000000001" || params["notify_url"] != "https://uat.agtim.xyz/payment-api/api/payments/webhook/alipay" ||
		params["return_url"] != "https://uat.agtim.xyz/me/credit" {
		t.Fatalf("form params = %+v", params)
	}
	app := testKeyPairOnce()
	if !verifyAlipayTestParams(t, params, &app.priv.PublicKey) {
		t.Fatalf("page-pay RSA2 signature does not verify")
	}
	var biz map[string]string
	if err := json.Unmarshal([]byte(params["biz_content"]), &biz); err != nil {
		t.Fatal(err)
	}
	if biz["out_trade_no"] != "topup_1" || biz["total_amount"] != "6.70" ||
		biz["product_code"] != "FAST_INSTANT_TRADE_PAY" || biz["subject"] != "Agents IM credits" {
		t.Fatalf("biz_content = %+v", biz)
	}

	if _, err := p.CreateSubscriptionCheckout(context.Background(), CheckoutInput{ID: "sub_1", Plan: "starter"}); err == nil {
		t.Fatal("alipay subscription must fail")
	} else {
		var unsupported *SubscriptionUnsupportedError
		if !errors.As(err, &unsupported) {
			t.Fatalf("want SubscriptionUnsupportedError, got %T", err)
		}
	}
	if _, err := NewAlipay(AlipayOptions{AppID: "x", SellerID: "y", AppPrivateKey: testPrivateKeyPEM(t, app.priv),
		AlipayPublicKey: testPublicKeyPEM(t, secondKeys.pub), GatewayURL: "https://openapi.alipay.com/gateway.do"}); err == nil {
		t.Fatal("non-sandbox gateway must be rejected")
	}
}

func alipayNotifyParams(status string) map[string]string {
	params := map[string]string{
		"app_id": "2021000000000001", "seller_id": "2088000000000001",
		"notify_id": "notify_1", "notify_type": "trade_status_sync",
		"notify_time": "2026-12-19 18:00:00",
		"trade_no":    "2026121922001400000000000001", "out_trade_no": "topup_1",
		"trade_status": status, "total_amount": "6.70", "charset": "utf-8", "sign_type": "RSA2",
	}
	return params
}

func alipayNotifyBody(t *testing.T, params map[string]string, priv *rsa.PrivateKey) []byte {
	t.Helper()
	signAlipayTestParams(t, params, priv)
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	return []byte(values.Encode())
}

func TestAlipayNotifyVerifiesRSA2AndValidatesBusinessFields(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	alipayKeys := secondKeys
	p := newAlipayTestProvider(t, now, nil)

	params := alipayNotifyParams("TRADE_SUCCESS")
	body := alipayNotifyBody(t, params, alipayKeys.priv)
	res := p.VerifyAndParseWebhook(body, http.Header{})
	if !res.OK || res.Event.Type != EventTopupCompleted {
		t.Fatalf("notify parse = %+v", res)
	}
	e := res.Event
	if e.TopupID != "topup_1" || e.EventID != "2026121922001400000000000001" ||
		e.AmountCNY != "6.70" || e.Currency != "CNY" || e.DedupeKey != "alipay:notify:notify_1" ||
		e.EventType != "alipay.notify.TRADE_SUCCESS" || e.Reason != "alipay:2026121922001400000000000001" {
		t.Fatalf("event = %+v", e)
	}

	// Tampering any field invalidates the signature.
	badParams := alipayNotifyParams("TRADE_SUCCESS")
	signAlipayTestParams(t, badParams, alipayKeys.priv)
	badParams["total_amount"] = "0.01"
	if bad := p.VerifyAndParseWebhook([]byte(url.Values{"total_amount": {"0.01"}, "app_id": {badParams["app_id"]}, "sign": {badParams["sign"]}, "sign_type": {"RSA2"}}.Encode()), http.Header{}); bad.OK {
		t.Fatalf("tampered notify accepted: %+v", bad)
	}

	// Wrong seller/app ids fail after a valid signature.
	wrongSeller := alipayNotifyParams("TRADE_SUCCESS")
	wrongSeller["seller_id"] = "2088999999999999"
	if bad := p.VerifyAndParseWebhook(alipayNotifyBody(t, wrongSeller, alipayKeys.priv), http.Header{}); bad.OK || bad.Error != "seller_mismatch" {
		t.Fatalf("seller mismatch = %+v", bad)
	}
	wrongApp := alipayNotifyParams("TRADE_SUCCESS")
	wrongApp["app_id"] = "2021999999999999"
	if bad := p.VerifyAndParseWebhook(alipayNotifyBody(t, wrongApp, alipayKeys.priv), http.Header{}); bad.OK || bad.Error != "app_id_mismatch" {
		t.Fatalf("app mismatch = %+v", bad)
	}

	// A refund/closure notification must never be treated as a payment.
	refund := alipayNotifyParams("TRADE_SUCCESS")
	refund["out_biz_no"] = "refund_1"
	refund["gmt_refund"] = "2026-12-19 18:01:00"
	refund["refund_fee"] = "6.70"
	if res := p.VerifyAndParseWebhook(alipayNotifyBody(t, refund, alipayKeys.priv), http.Header{}); !res.OK || res.Event.Type != EventIgnored {
		t.Fatalf("refund notify = %+v", res)
	}
	waiting := alipayNotifyParams("WAIT_BUYER_PAY")
	if res := p.VerifyAndParseWebhook(alipayNotifyBody(t, waiting, alipayKeys.priv), http.Header{}); !res.OK || res.Event.Type != EventIgnored {
		t.Fatalf("waiting notify = %+v", res)
	}
	closure := alipayNotifyParams("TRADE_CLOSED")
	if res := p.VerifyAndParseWebhook(alipayNotifyBody(t, closure, alipayKeys.priv), http.Header{}); !res.OK || res.Event.Type != EventIgnored {
		t.Fatalf("closed notify = %+v", res)
	}

	// Amount precision >2 is invalid (never silently rounded for notifications).
	invalidAmount := alipayNotifyParams("TRADE_SUCCESS")
	invalidAmount["total_amount"] = "6.700"
	if res := p.VerifyAndParseWebhook(alipayNotifyBody(t, invalidAmount, alipayKeys.priv), http.Header{}); res.OK || res.Error != "invalid_amount" {
		t.Fatalf("invalid amount = %+v", res)
	}
}

func signedAlipayQueryResponse(t *testing.T, priv *rsa.PrivateKey, node string) string {
	t.Helper()
	digest := sha256.Sum256([]byte(node))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return `{"alipay_trade_query_response":` + node + `,"sign":"` + base64.StdEncoding.EncodeToString(sig) + `"}`
}

func TestAlipayQueryVerifiesResponseSignatureAndMapsPaidStatus(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	alipayKeys := secondKeys
	node := `{"code":"10000","msg":"Success","out_trade_no":"topup_1","trade_no":"2026121922001400000000000001","trade_status":"TRADE_SUCCESS","total_amount":"6.70"}`
	var responseBody string
	var received url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		received, _ = url.ParseQuery(string(raw))
		_, _ = io.WriteString(w, responseBody)
	}))
	defer srv.Close()
	p := newAlipayTestProvider(t, now, testHTTPClient(t, srv.URL))
	responseBody = signedAlipayQueryResponse(t, alipayKeys.priv, node)

	outcome, err := p.QueryTopup(context.Background(), CheckoutInput{ID: "topup_1", AmountCNY: "6.70"})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Paid || outcome.Event == nil || outcome.Event.AmountCNY != "6.70" ||
		outcome.Event.TopupID != "topup_1" || outcome.Event.EventID != "2026121922001400000000000001" ||
		outcome.Event.Type != EventTopupCompleted {
		t.Fatalf("outcome = %+v event=%+v", outcome, outcome.Event)
	}
	if received.Get("method") != "alipay.trade.query" || received.Get("app_id") != "2021000000000001" {
		t.Fatalf("query params = %v", received)
	}
	app := testKeyPairOnce()
	queryParams := map[string]string{}
	for key := range received {
		queryParams[key] = received.Get(key)
	}
	if !verifyAlipayTestParams(t, queryParams, &app.priv.PublicKey) {
		t.Fatal("query request signature does not verify")
	}
	var biz map[string]string
	_ = json.Unmarshal([]byte(queryParams["biz_content"]), &biz)
	if biz["out_trade_no"] != "topup_1" {
		t.Fatalf("query biz = %+v", biz)
	}

	// Non-paid status is not a success.
	waitingNode := `{"code":"10000","msg":"Success","out_trade_no":"topup_1","trade_no":"t","trade_status":"WAIT_BUYER_PAY","total_amount":"6.70"}`
	responseBody = signedAlipayQueryResponse(t, alipayKeys.priv, waitingNode)
	outcome, err = p.QueryTopup(context.Background(), CheckoutInput{ID: "topup_1", AmountCNY: "6.70"})
	if err != nil || outcome.Paid {
		t.Fatalf("waiting outcome = %+v err=%v", outcome, err)
	}

	// A response signed with the wrong key is rejected.
	responseBody = signedAlipayQueryResponse(t, app.priv, node)
	if _, err := p.QueryTopup(context.Background(), CheckoutInput{ID: "topup_1", AmountCNY: "6.70"}); err == nil {
		t.Fatal("unsigned/wrong-key query response must fail")
	}

	// A paid response for a different amount is rejected.
	wrongAmountNode := strings.Replace(node, `"6.70"`, `"6.71"`, 1)
	responseBody = signedAlipayQueryResponse(t, alipayKeys.priv, wrongAmountNode)
	if _, err := p.QueryTopup(context.Background(), CheckoutInput{ID: "topup_1", AmountCNY: "6.70"}); err == nil {
		t.Fatal("amount mismatch must fail")
	}
}
