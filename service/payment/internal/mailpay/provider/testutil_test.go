package provider

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type testRSAKeyPair struct {
	private    *rsa.PrivateKey
	privatePEM string
	publicPEM  string
}

var (
	testKeysOnce sync.Once
	testKeys     testRSAKeyPair
	testKeysErr  error
)

func testKeyPair(t *testing.T) testRSAKeyPair {
	t.Helper()
	testKeysOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			testKeysErr = err
			return
		}
		privatePEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
		if err != nil {
			testKeysErr = err
			return
		}
		publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
		testKeys = testRSAKeyPair{private: key, privatePEM: string(privatePEM), publicPEM: string(publicPEM)}
	})
	if testKeysErr != nil {
		t.Fatalf("generate test RSA key: %v", testKeysErr)
	}
	return testKeys
}

func waffoTestSign(priv *rsa.PrivateKey, method, path, timestamp string, body []byte) string {
	bodyHash := sha256.Sum256(body)
	canonical := method + "\n" + path + "\n" + timestamp + "\n" + base64.StdEncoding.EncodeToString(bodyHash[:])
	digest := sha256.Sum256([]byte(canonical))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	return base64.StdEncoding.EncodeToString(signature)
}

func signWaffoWebhook(priv *rsa.PrivateKey, timestamp string, payload []byte) string {
	digest := sha256.Sum256([]byte(timestamp + "." + string(payload)))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	return "t=" + timestamp + ",v1=" + base64.StdEncoding.EncodeToString(signature)
}

func creemTestSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func newWaffoTestProvider(t *testing.T, now time.Time, baseURL string) *Waffo {
	t.Helper()
	keys := testKeyPair(t)
	p, err := NewWaffo(WaffoOptions{
		MerchantID:       "MER_test",
		PrivateKey:       keys.privatePEM,
		StoreID:          "STO_1",
		ProductID:        "PROD_mail",
		WebhookEnv:       "test",
		WebhookPublicKey: keys.publicPEM,
		APIBaseURL:       baseURL,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewWaffo: %v", err)
	}
	return p
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func newCreemTestProvider(t *testing.T, baseURL string, transport http.RoundTripper) *Creem {
	t.Helper()
	p, err := NewCreem(CreemOptions{
		APIKey:        "creem_test_key",
		WebhookSecret: "whsec_test",
		ProductID:     "prod_mail",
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
