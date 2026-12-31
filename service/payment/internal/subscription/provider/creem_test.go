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

const testSubID = "ssub_0123456789abcdef0123456789abcdef"

func TestCreemCreateCheckoutBodyHasNoCustomPrice(t *testing.T) {
	var (
		gotMethod, gotURL, gotAPIKey string
		gotBody                      map[string]any
	)
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotMethod = r.Method
		gotURL = r.URL.String()
		gotAPIKey = r.Header.Get("x-api-key")
		gotBody = mustReadJSONBody(t, r)
		return httpJSONResponse(http.StatusOK, `{"id":"chk_1","checkout_url":"https://checkout.creem.io/1","expires_at":"2026-02-01T00:00:00.000Z"}`), nil
	})
	p := newCreemTestProvider(t, "https://api.creem.io", transport)
	successURL := "https://agtim.io/me/subscription?checkout=success"
	result, err := p.CreateCheckout(context.Background(), CheckoutRequest{
		SubscriptionID: testSubID,
		OwnerAccountID: "hum_owner_1",
		OwnerEmail:     "owner@example.test",
		Plan:           "plus",
		ProductID:      "prod_plus",
		SuccessURL:     successURL,
	})
	if err != nil {
		t.Fatalf("CreateCheckout: %v", err)
	}
	if gotMethod != http.MethodPost || gotURL != "https://api.creem.io/v1/checkouts" {
		t.Fatalf("request = %s %s", gotMethod, gotURL)
	}
	if gotAPIKey != "creem_test_key" {
		t.Fatalf("x-api-key = %q", gotAPIKey)
	}
	if _, present := gotBody["custom_price"]; present {
		t.Fatalf("subscription checkout must not send custom_price: %+v", gotBody)
	}
	if gotBody["request_id"] != testSubID || gotBody["product_id"] != "prod_plus" || gotBody["success_url"] != successURL {
		t.Fatalf("body = %+v", gotBody)
	}
	if fmt.Sprint(gotBody["units"]) != "1" {
		t.Fatalf("units = %v", gotBody["units"])
	}
	metadata, _ := gotBody["metadata"].(map[string]any)
	if metadata["owner_account_id"] != "hum_owner_1" || metadata["subscription_id"] != testSubID || metadata["plan"] != "plus" {
		t.Fatalf("metadata = %+v", metadata)
	}
	customer, _ := gotBody["customer"].(map[string]any)
	if customer["email"] != "owner@example.test" {
		t.Fatalf("customer = %+v", customer)
	}
	if result.CheckoutURL != "https://checkout.creem.io/1" || result.SessionID != "chk_1" {
		t.Fatalf("result = %+v", result)
	}
	if result.ExpiresAt == nil || !result.ExpiresAt.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expiresAt = %v", result.ExpiresAt)
	}
}

func TestCreemCreateCheckoutRejectsWrongProductOrBadURL(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	base := CheckoutRequest{
		SubscriptionID: testSubID,
		OwnerAccountID: "hum_owner_1",
		Plan:           "plus",
		ProductID:      "prod_plus",
		SuccessURL:     "https://agtim.io/me/subscription?checkout=success",
	}
	bad := base
	bad.ProductID = "prod_starter"
	if _, err := p.CreateCheckout(context.Background(), bad); err == nil {
		t.Fatal("mismatched product must fail")
	}
	bad = base
	bad.SuccessURL = "http://agtim.io/me/subscription?checkout=success"
	if _, err := p.CreateCheckout(context.Background(), bad); err == nil {
		t.Fatal("non-https success URL must fail")
	}
	bad = base
	bad.Plan = "enterprise"
	if _, err := p.CreateCheckout(context.Background(), bad); err == nil {
		t.Fatal("unknown plan must fail")
	}
}

func TestCreemMutationRequestBodies(t *testing.T) {
	type recorded struct {
		method string
		url    string
		body   map[string]any
	}
	var calls []recorded
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := map[string]any{}
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		calls = append(calls, recorded{method: r.Method, url: r.URL.String(), body: body})
		switch {
		case strings.HasSuffix(r.URL.Path, "/upgrade"):
			productID := "prod_pro"
			if body["product_id"] == "prod_starter" {
				productID = "prod_starter"
			}
			return httpJSONResponse(http.StatusOK, `{"id":"crem_sub_1","status":"active","product":{"id":"`+productID+`"},"customer":{"id":"cus_1"},"current_period_start_date":"2026-01-01T00:00:00.000Z","current_period_end_date":"2026-02-01T00:00:00.000Z"}`), nil
		case strings.HasSuffix(r.URL.Path, "/cancel"), strings.HasSuffix(r.URL.Path, "/resume"):
			return httpJSONResponse(http.StatusOK, `{"id":"crem_sub_1","status":"active","product":{"id":"prod_pro"},"current_period_end_date":"2026-02-01T00:00:00.000Z"}`), nil
		case strings.HasSuffix(r.URL.Path, "/billing"):
			return httpJSONResponse(http.StatusOK, `{"customer_portal_link":"https://www.creem.io/billing?token=abc"}`), nil
		default:
			return httpJSONResponse(http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})
	p := newCreemTestProvider(t, "https://api.creem.io", transport)

	snapshot, err := p.Upgrade(context.Background(), "crem_sub_1", "prod_pro", UpdateBehaviorProrationChargeImmediately)
	if err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	if snapshot.Plan != "pro" || snapshot.ProductID != "prod_pro" || snapshot.CurrentPeriodEnd == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if _, err := p.Cancel(context.Background(), "crem_sub_1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := p.Resume(context.Background(), "crem_sub_1"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	link, err := p.Portal(context.Background(), "cus_1")
	if err != nil {
		t.Fatalf("Portal: %v", err)
	}
	if link != "https://www.creem.io/billing?token=abc" {
		t.Fatalf("portal link = %q", link)
	}
	if len(calls) != 4 {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].url != "https://api.creem.io/v1/subscriptions/crem_sub_1/upgrade" ||
		calls[0].body["product_id"] != "prod_pro" ||
		calls[0].body["update_behavior"] != "proration-charge-immediately" {
		t.Fatalf("upgrade call = %+v", calls[0])
	}
	if calls[1].url != "https://api.creem.io/v1/subscriptions/crem_sub_1/cancel" ||
		calls[1].body["mode"] != "scheduled" || calls[1].body["onExecute"] != "cancel" {
		t.Fatalf("cancel call = %+v", calls[1])
	}
	if calls[2].url != "https://api.creem.io/v1/subscriptions/crem_sub_1/resume" {
		t.Fatalf("resume call = %+v", calls[2])
	}
	if calls[3].url != "https://api.creem.io/v1/customers/billing" || calls[3].body["customer_id"] != "cus_1" {
		t.Fatalf("portal call = %+v", calls[3])
	}

	// proration-none is accepted for scheduled downgrades.
	if _, err := p.Upgrade(context.Background(), "crem_sub_1", "prod_starter", UpdateBehaviorProrationNone); err != nil {
		t.Fatalf("proration-none upgrade: %v", err)
	}
	if _, err := p.Upgrade(context.Background(), "crem_sub_1", "prod_starter", "invalid"); err == nil {
		t.Fatal("invalid update behavior must fail")
	}
	if _, err := p.Upgrade(context.Background(), "crem_sub_1", "prod_unknown", UpdateBehaviorProrationNone); err == nil {
		t.Fatal("unknown product must fail")
	}
}

func TestCreem402IsPreserved(t *testing.T) {
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return httpJSONResponse(http.StatusPaymentRequired, `{"message":"card declined","code":"card_declined"}`), nil
	})
	p := newCreemTestProvider(t, "https://api.creem.io", transport)
	_, err := p.Upgrade(context.Background(), "crem_sub_1", "prod_pro", UpdateBehaviorProrationChargeImmediately)
	apiErr, ok := err.(*CreemAPIError)
	if !ok || apiErr.Status != http.StatusPaymentRequired || apiErr.Code != "card_declined" {
		t.Fatalf("err = %#v", err)
	}
}

func TestCreemConfigRequiresHTTPSAndAllProducts(t *testing.T) {
	base := CreemOptions{
		APIKey:        "api-key-secret-value",
		WebhookSecret: "webhook-secret-value",
		ProductIDs:    testProducts(),
	}
	for _, url := range []string{"https://api.creem.io", "https://test-api.creem.io", ""} {
		opts := base
		opts.APIBaseURL = url
		p, err := NewCreem(opts)
		if err != nil {
			t.Fatalf("base %q must be accepted: %v", url, err)
		}
		if p.Environment() != "production" {
			t.Fatalf("default env = %q", p.Environment())
		}
	}
	for _, url := range []string{"http://api.creem.io", "http://127.0.0.1:8080", "ftp://api.creem.io"} {
		opts := base
		opts.APIBaseURL = url
		if _, err := NewCreem(opts); err == nil || !IsConfigError(err) {
			t.Fatalf("base %q must be rejected, got %v", url, err)
		}
	}
	opts := base
	opts.Env = "staging"
	if _, err := NewCreem(opts); err == nil || !IsConfigError(err) {
		t.Fatalf("invalid env must fail, got %v", err)
	}
	opts = base
	opts.ProductIDs = map[string]string{"starter": "p1", "plus": "p2", "pro": "p3"}
	_, err := NewCreem(opts)
	if err == nil || !IsConfigError(err) || !strings.Contains(err.Error(), "SUBSCRIPTION_PRODUCT_MAX") {
		t.Fatalf("missing product error = %v", err)
	}
	opts = base
	opts.APIKey = "api-key-secret-value"
	opts.WebhookSecret = ""
	_, err = NewCreem(opts)
	if err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_CREEM_WEBHOOK_SECRET") || strings.Contains(err.Error(), "api-key-secret-value") {
		t.Fatalf("missing secret error = %v", err)
	}
	if _, err := NewCreem(CreemOptions{}); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_CREEM_API_KEY") || !strings.Contains(err.Error(), "SUBSCRIPTION_CREEM_WEBHOOK_SECRET") {
		t.Fatalf("missing all: %v", err)
	}
}

func TestCreemWebhookVerifiesSignatureAndParsesEvents(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	payload := testSubscriptionObject("evt_1", "subscription.paid", "prod_pro", testSubID, "2026-02-01T00:00:00.000Z")
	for _, prefix := range []bool{false, true} {
		sig := creemTestSign("whsec_test", payload)
		if prefix {
			sig = "sha256=" + sig
		}
		res := p.ParseWebhook(payload, http.Header{"Creem-Signature": []string{sig}})
		if !res.OK || res.Ignored {
			t.Fatalf("prefix=%v result = %+v", prefix, res)
		}
		ev := res.Event
		if ev.EventID != "evt_1" || ev.EventType != "subscription.paid" || ev.SubscriptionID != testSubID ||
			ev.ProviderSubscriptionID != "crem_sub_1" || ev.ProviderCustomerID != "cus_1" ||
			ev.OwnerAccountID != "hum_owner_1" || ev.Plan != "pro" || ev.ProductID != "prod_pro" ||
			ev.CurrentPeriodEnd == nil || !ev.CurrentPeriodEnd.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) ||
			ev.CreatedAt.IsZero() {
			t.Fatalf("event = %+v", ev)
		}
	}
	header := signedPayload("whsec_test", payload)
	header.Set("Creem-Signature", strings.ToUpper(header.Get("Creem-Signature")))
	if res := p.ParseWebhook(payload, header); !res.OK {
		t.Fatalf("uppercase signature = %+v", res)
	}
	if bad := p.ParseWebhook([]byte(strings.Replace(string(payload), "prod_pro", "prod_max", 1)), signedPayload("whsec_test", payload)); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("tampered = %+v", bad)
	}
	if bad := p.ParseWebhook(payload, http.Header{}); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "missing_signature" {
		t.Fatalf("missing signature = %+v", bad)
	}
	if bad := p.ParseWebhook(payload, http.Header{"Creem-Signature": []string{strings.Repeat("0", 64)}}); bad.OK || bad.Status != http.StatusUnauthorized || bad.Error != "invalid_signature" {
		t.Fatalf("wrong signature = %+v", bad)
	}
	// Unknown event types are verified then acknowledged and ignored.
	ignored := []byte(`{"id":"evt_x","eventType":"refund.created","created_at":1767225600000,"object":{}}`)
	if got := p.ParseWebhook(ignored, signedPayload("whsec_test", ignored)); !got.OK || !got.Ignored {
		t.Fatalf("ignored event = %+v", got)
	}
}

func TestCreemWebhookParsesCheckoutCompletedAndMapsProductNotMetadataPlan(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	payload := []byte(`{"id":"evt_c","eventType":"checkout.completed","created_at":1767225600000,"object":{"id":"chk_1","request_id":"` + testSubID + `","status":"completed","product":{"id":"prod_starter"},"subscription":{"id":"crem_sub_9"},"customer":{"id":"cus_9"},"metadata":{"owner_account_id":"hum_owner_1","subscription_id":"` + testSubID + `","plan":"max"}}}`)
	res := p.ParseWebhook(payload, signedPayload("whsec_test", payload))
	if !res.OK || res.Ignored {
		t.Fatalf("result = %+v", res)
	}
	ev := res.Event
	if ev.SubscriptionID != testSubID || ev.ProviderSubscriptionID != "crem_sub_9" || ev.ProviderCustomerID != "cus_9" ||
		ev.Plan != "starter" || ev.OwnerAccountID != "hum_owner_1" {
		t.Fatalf("event = %+v", ev)
	}
	// upgraded product must map to the new plan even when metadata.plan is stale
	upgraded := testSubscriptionObject("evt_u", "subscription.update", "prod_max", testSubID, "2026-02-01T00:00:00.000Z")
	res = p.ParseWebhook(upgraded, signedPayload("whsec_test", upgraded))
	if !res.OK || res.Event.Plan != "max" {
		t.Fatalf("upgraded event = %+v", res)
	}
}

func TestCreemWebhookRejections(t *testing.T) {
	p := newCreemTestProvider(t, "https://api.creem.io", nil)
	check := func(t *testing.T, payload []byte, status int, code string) {
		t.Helper()
		got := p.ParseWebhook(payload, signedPayload("whsec_test", payload))
		if got.OK || got.Status != status || got.Error != code {
			t.Fatalf("result = %+v; want status %d code %s", got, status, code)
		}
	}
	base := string(testSubscriptionObject("evt_1", "subscription.paid", "prod_pro", testSubID, "2026-02-01T00:00:00.000Z"))
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"invalid json", "{", 400, "invalid_json"},
		{"missing event id", strings.Replace(base, `"id":"evt_1",`, "", 1), 400, "invalid_event"},
		{"missing event type", strings.Replace(base, `"eventType":"subscription.paid",`, "", 1), 400, "invalid_event"},
		{"missing created_at", strings.Replace(base, `"created_at":1767225600000,`, "", 1), 400, "invalid_event_created_at"},
		{"missing owner", strings.Replace(base, `"owner_account_id":"hum_owner_1",`, "", 1), 400, "invalid_owner_metadata"},
		{"invalid owner", strings.Replace(base, `"hum_owner_1"`, `"agt_owner_1"`, 1), 400, "invalid_owner_metadata"},
		{"unknown product", strings.Replace(base, `"prod_pro"`, `"prod_other"`, 1), 400, "product_mismatch"},
		{"missing product", strings.Replace(base, `"product":{"id":"prod_pro"},`, "", 1), 400, "missing_product_id"},
		{"missing period end", strings.Replace(base, `"current_period_end_date":"2026-02-01T00:00:00.000Z"`, `"current_period_end_date":null`, 1), 400, "missing_period_end"},
		{"invalid period", strings.Replace(base, `"2026-02-01T00:00:00.000Z"`, `"2025-12-01T00:00:00.000Z"`, 1), 400, "invalid_period"},
		{"missing provider sub id", strings.Replace(base, `"id":"crem_sub_1",`, "", 1), 400, "missing_provider_subscription_id"},
		{"invalid subscription metadata", strings.Replace(base, `"subscription_id":"`+testSubID+`"`, `"subscription_id":"other"`, 1), 400, "invalid_subscription_metadata"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { check(t, []byte(tc.body), tc.status, tc.code) })
	}
	// checkout.completed correlation mismatch
	checkout := `{"id":"evt_c","eventType":"checkout.completed","created_at":1767225600000,"object":{"request_id":"` + testSubID + `","product":{"id":"prod_pro"},"metadata":{"owner_account_id":"hum_owner_1","subscription_id":"ssub_ffffffffffffffffffffffffffffffff"}}}`
	check(t, []byte(checkout), 400, "subscription_id_mismatch")
	checkoutNoSub := `{"id":"evt_c","eventType":"checkout.completed","created_at":1767225600000,"object":{"product":{"id":"prod_pro"},"metadata":{"owner_account_id":"hum_owner_1"}}}`
	check(t, []byte(checkoutNoSub), 400, "missing_subscription_id")
}
