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

// newGitHubHTTPClient returns an HTTP client that tunnels GitHub OAuth/REST
// requests (token exchange, /user, /user/emails) through the outbound fetch
// proxy, because mainland egress may not reach github.com. GITHUB_FETCH_PROXY
// wins; the already-configured GOOGLE_FETCH_PROXY is the fallback so a single
// egress proxy serves both login providers. No proxy configured means the
// default client (direct).
func newGitHubHTTPClient() *http.Client {
	proxy := strings.TrimSpace(os.Getenv("GITHUB_FETCH_PROXY"))
	secret := strings.TrimSpace(os.Getenv("GITHUB_FETCH_SECRET"))
	if proxy == "" {
		proxy = strings.TrimSpace(os.Getenv("GOOGLE_FETCH_PROXY"))
		secret = strings.TrimSpace(os.Getenv("GOOGLE_FETCH_SECRET"))
	}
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
	// Forward end-to-end headers. GitHub's REST API needs Authorization,
	// User-Agent and X-GitHub-Api-Version (not only Accept/Content-Type), and the
	// proxy must pass them upstream. Hop-by-hop headers are never forwarded.
	for key, values := range req.Header {
		canonical := http.CanonicalHeaderKey(key)
		if hopByHopHeaders[canonical] || canonical == "Content-Length" {
			continue
		}
		out.Header[canonical] = append([]string(nil), values...)
	}
	if t.secret != "" {
		out.Header.Set("X-CIMD-Secret", t.secret)
	}
	return t.next.RoundTrip(out)
}

// hopByHopHeaders are connection-scoped and must not be forwarded by a proxy
// (RFC 7230 §6.1).
var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Proxy-Connection":    true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}
