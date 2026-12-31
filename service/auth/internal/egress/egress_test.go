package egress

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewGitHubHTTPClientPrefersGitHubProxy(t *testing.T) {
	t.Setenv("GITHUB_FETCH_PROXY", "https://github-proxy.example/fetch")
	t.Setenv("GITHUB_FETCH_SECRET", "github-secret")
	t.Setenv("GOOGLE_FETCH_PROXY", "https://google-proxy.example/fetch")
	t.Setenv("GOOGLE_FETCH_SECRET", "google-secret")

	client := NewGitHubHTTPClient()
	if client == nil {
		t.Fatal("expected a proxying client")
	}
	transport, ok := client.Transport.(*hostSplitTransport)
	if !ok {
		t.Fatalf("transport = %T, want *hostSplitTransport", client.Transport)
	}
	if transport.proxyHost != "github.com" {
		t.Fatalf("proxyHost = %q, want github.com", transport.proxyHost)
	}
	proxy, ok := transport.proxy.(*fetchProxyTransport)
	if !ok {
		t.Fatalf("proxy transport = %T, want *fetchProxyTransport", transport.proxy)
	}
	if proxy.base != "https://github-proxy.example/fetch" || proxy.secret != "github-secret" {
		t.Fatalf("proxy transport = %+v", proxy)
	}
}

// The token endpoint host goes through the proxy, while the REST API host stays
// direct so Authorization survives (the fetch proxy drops request headers).
func TestGitHubTransportSplitsTokenHostFromAPIHost(t *testing.T) {
	var proxied []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied = append(proxied, r.URL.Query().Get("url"))
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer proxy.Close()

	transport := &hostSplitTransport{
		proxyHost: "github.com",
		proxy:     &fetchProxyTransport{base: proxy.URL, next: http.DefaultTransport},
		direct:    roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errDirectProbe }),
	}

	tokenReq, _ := http.NewRequest(http.MethodPost, "https://github.com/login/oauth/access_token", nil)
	if resp, err := transport.RoundTrip(tokenReq); err != nil {
		t.Fatalf("token round trip: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if len(proxied) != 1 || proxied[0] != "https://github.com/login/oauth/access_token" {
		t.Fatalf("proxied = %v", proxied)
	}

	apiReq, _ := http.NewRequest(http.MethodGet, "https://api.github.com/user", nil)
	if _, err := transport.RoundTrip(apiReq); !errors.Is(err, errDirectProbe) {
		t.Fatalf("api round trip err = %v, want direct", err)
	}
	if len(proxied) != 1 {
		t.Fatalf("api.github.com must not be proxied, proxied = %v", proxied)
	}
}

var errDirectProbe = errors.New("direct")

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestNewGitHubHTTPClientIgnoresOtherProxies(t *testing.T) {
	t.Setenv("GITHUB_FETCH_PROXY", "")
	t.Setenv("GITHUB_FETCH_SECRET", "")
	t.Setenv("GOOGLE_FETCH_PROXY", "https://google-proxy.example/fetch")
	t.Setenv("GOOGLE_FETCH_SECRET", "google-secret")
	t.Setenv("CIMD_FETCH_PROXY", "https://cimd-proxy.example/fetch")
	t.Setenv("CIMD_FETCH_SECRET", "cimd-secret")

	if client := NewGitHubHTTPClient(); client != nil {
		t.Fatalf("client = %+v, want nil (direct, no cross-provider fallback)", client)
	}
}

func TestNewGitHubHTTPClientDirectWhenUnconfigured(t *testing.T) {
	t.Setenv("GITHUB_FETCH_PROXY", "")
	t.Setenv("GOOGLE_FETCH_PROXY", "")
	t.Setenv("CIMD_FETCH_PROXY", "")
	if client := NewGitHubHTTPClient(); client != nil {
		t.Fatalf("client = %+v, want nil (direct)", client)
	}
}

func TestFetchProxyTransportRewritesRequest(t *testing.T) {
	var gotURL, gotSecret, gotAccept, gotAuth, gotUserAgent, gotAPIVersion string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.Query().Get("url")
		gotSecret = r.Header.Get("X-CIMD-Secret")
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		gotUserAgent = r.Header.Get("User-Agent")
		gotAPIVersion = r.Header.Get("X-GitHub-Api-Version")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer proxy.Close()

	client := &http.Client{Transport: &fetchProxyTransport{
		base:   proxy.URL,
		secret: "shared-secret",
		next:   http.DefaultTransport,
	}}
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer gho_test_token")
	req.Header.Set("User-Agent", "agents-im-oauth")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)

	if gotURL != "https://api.github.com/user" {
		t.Fatalf("proxied url = %q", gotURL)
	}
	if gotSecret != "shared-secret" {
		t.Fatalf("proxy secret header = %q", gotSecret)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Fatalf("proxied accept header = %q", gotAccept)
	}
	// GitHub requires these upstream headers; the proxy must receive them.
	if gotAuth != "Bearer gho_test_token" {
		t.Fatalf("proxied authorization header = %q", gotAuth)
	}
	if gotUserAgent != "agents-im-oauth" {
		t.Fatalf("proxied user-agent = %q", gotUserAgent)
	}
	if gotAPIVersion != "2022-11-28" {
		t.Fatalf("proxied api version = %q", gotAPIVersion)
	}
	if !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("body = %s", body)
	}
}

func TestNewGoogleHTTPClientDirectWhenUnconfigured(t *testing.T) {
	t.Setenv("GOOGLE_FETCH_PROXY", "")
	t.Setenv("GOOGLE_FETCH_SECRET", "ignored-without-proxy")

	client, err := NewGoogleHTTPClient()
	if err != nil {
		t.Fatalf("NewGoogleHTTPClient: %v", err)
	}
	if client != nil {
		t.Fatalf("client = %+v, want nil (direct egress)", client)
	}
}

// A malformed proxy must fail startup instead of silently falling back to
// direct egress: a half-configured proxy otherwise looks healthy until the
// first Google login.
func TestNewGoogleHTTPClientRejectsMalformedProxy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		proxy string
	}{
		{"no-scheme", "cimd.agtim.xyz/fetch"},
		{"not-https", "http://cimd.agtim.xyz/fetch"},
		{"no-host", "https:///fetch"},
		{"unparsable", "://bad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_FETCH_PROXY", tc.proxy)
			t.Setenv("GOOGLE_FETCH_SECRET", "secret")
			if _, err := NewGoogleHTTPClient(); err == nil {
				t.Fatalf("proxy %q accepted, want error", tc.proxy)
			}
		})
	}
}

func TestNewGoogleHTTPClientUsesFetchProxy(t *testing.T) {
	t.Setenv("GOOGLE_FETCH_PROXY", "https://google-proxy.example/fetch")
	t.Setenv("GOOGLE_FETCH_SECRET", "google-secret")

	client, err := NewGoogleHTTPClient()
	if err != nil {
		t.Fatalf("NewGoogleHTTPClient: %v", err)
	}
	if client == nil {
		t.Fatal("expected a proxying client")
	}
	transport, ok := client.Transport.(*fetchProxyTransport)
	if !ok {
		t.Fatalf("transport = %T, want *fetchProxyTransport", client.Transport)
	}
	if transport.base != "https://google-proxy.example/fetch" || transport.secret != "google-secret" {
		t.Fatalf("proxy transport = %+v", transport)
	}
}
