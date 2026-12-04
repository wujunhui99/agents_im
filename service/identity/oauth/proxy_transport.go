package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// newGoogleHTTPClient returns an HTTP client that tunnels Google OIDC requests
// (discovery, JWKS, token exchange) through the outbound fetch proxy. Mainland
// egress cannot reach accounts.google.com directly; the proxy runs on a network
// that can. No proxy configured means the default client (direct).
func newGoogleHTTPClient() *http.Client {
	proxy := strings.TrimSpace(os.Getenv("GOOGLE_FETCH_PROXY"))
	secret := strings.TrimSpace(os.Getenv("GOOGLE_FETCH_SECRET"))
	if proxy == "" {
		proxy = strings.TrimSpace(os.Getenv("CIMD_FETCH_PROXY"))
		secret = strings.TrimSpace(os.Getenv("CIMD_FETCH_SECRET"))
	}
	if proxy == "" {
		return nil
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &fetchProxyTransport{
			base:   proxy,
			secret: secret,
			next:   http.DefaultTransport,
		},
	}
}

type fetchProxyTransport struct {
	base   string
	secret string
	next   http.RoundTripper
}

func (t *fetchProxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("fetch proxy: nil request")
	}
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(req.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		_ = req.Body.Close()
	}

	target := t.base + "?url=" + url.QueryEscape(req.URL.String())
	out, err := http.NewRequestWithContext(req.Context(), req.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		out.Header.Set("Content-Type", ct)
	}
	if accept := req.Header.Get("Accept"); accept != "" {
		out.Header.Set("Accept", accept)
	}
	if t.secret != "" {
		out.Header.Set("X-CIMD-Secret", t.secret)
	}
	return t.next.RoundTrip(out)
}
