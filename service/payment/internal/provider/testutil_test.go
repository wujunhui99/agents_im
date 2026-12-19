package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/url"
	"sync"
	"testing"
)

type testKeyPair struct {
	priv *rsa.PrivateKey
	pub  *rsa.PublicKey
}

var (
	keyOnce    sync.Once
	sharedKeys *testKeyPair
	secondKeys *testKeyPair
)

func testKeyPairOnce() *testKeyPair {
	keyOnce.Do(func() {
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		sharedKeys = &testKeyPair{priv: priv, pub: &priv.PublicKey}
		priv2, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		secondKeys = &testKeyPair{priv: priv2, pub: &priv2.PublicKey}
	})
	return sharedKeys
}

func testPrivateKeyPEM(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func testPublicKeyPEM(t *testing.T, key *rsa.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// rewriteTransport lets tests exercise the production host restrictions while
// sending requests to an httptest server. Requests still carry the real
// (test/sandbox) URL in the provider code.
type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = rt.target.Scheme
	clone.URL.Host = rt.target.Host
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func testHTTPClient(t *testing.T, rawBaseURL string) *http.Client {
	t.Helper()
	parsed, err := url.Parse(rawBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: rewriteTransport{target: parsed}}
}
