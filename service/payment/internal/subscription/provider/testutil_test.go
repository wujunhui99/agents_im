package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testProducts() map[string]string {
	return map[string]string{
		"starter": "prod_starter",
		"plus":    "prod_plus",
		"pro":     "prod_pro",
		"max":     "prod_max",
	}
}

func newCreemTestProvider(t *testing.T, baseURL string, transport http.RoundTripper) *Creem {
	t.Helper()
	p, err := NewCreem(CreemOptions{
		APIKey:        "creem_test_key",
		WebhookSecret: "whsec_test",
		ProductIDs:    testProducts(),
		APIBaseURL:    baseURL,
		Env:           "test",
		HTTPClient:    &http.Client{Transport: transport},
		Now:           func() time.Time { return time.Unix(1700000000, 0).UTC() },
	})
	if err != nil {
		t.Fatalf("NewCreem: %v", err)
	}
	return p
}

func creemTestSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func testSubscriptionObject(eventID, eventType, productID, subID string, periodEnd string) []byte {
	return []byte(`{"id":"` + eventID + `","eventType":"` + eventType + `","created_at":1767225600000,"object":{"id":"crem_sub_1","object":"subscription","status":"active","product":{"id":"` + productID + `"},"customer":{"id":"cus_1"},"metadata":{"owner_account_id":"hum_owner_1","subscription_id":"` + subID + `","plan":"pro"},"current_period_start_date":"2026-01-01T00:00:00.000Z","current_period_end_date":"` + periodEnd + `"}}`)
}

func signedPayload(secret string, payload []byte) http.Header {
	return http.Header{"Creem-Signature": []string{creemTestSign(secret, payload)}}
}

func mustReadJSONBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var decoded map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	return decoded
}
