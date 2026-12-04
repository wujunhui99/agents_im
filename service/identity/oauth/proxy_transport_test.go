package main

import (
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

	client := newGitHubHTTPClient()
	if client == nil {
		t.Fatal("expected a proxying client")
	}
	transport, ok := client.Transport.(*fetchProxyTransport)
	if !ok {
		t.Fatalf("transport = %T, want *fetchProxyTransport", client.Transport)
	}
	if transport.base != "https://github-proxy.example/fetch" || transport.secret != "github-secret" {
		t.Fatalf("transport = %+v", transport)
	}
}

func TestNewGitHubHTTPClientFallsBackToGoogleProxy(t *testing.T) {
	t.Setenv("GITHUB_FETCH_PROXY", "")
	t.Setenv("GITHUB_FETCH_SECRET", "")
	t.Setenv("GOOGLE_FETCH_PROXY", "https://google-proxy.example/fetch")
	t.Setenv("GOOGLE_FETCH_SECRET", "google-secret")
	t.Setenv("CIMD_FETCH_PROXY", "")

	transport, ok := newGitHubHTTPClient().Transport.(*fetchProxyTransport)
	if !ok {
		t.Fatal("expected the Google fetch proxy to be reused")
	}
	if transport.base != "https://google-proxy.example/fetch" || transport.secret != "google-secret" {
		t.Fatalf("transport = %+v", transport)
	}
}

func TestNewGitHubHTTPClientDirectWhenUnconfigured(t *testing.T) {
	t.Setenv("GITHUB_FETCH_PROXY", "")
	t.Setenv("GOOGLE_FETCH_PROXY", "")
	t.Setenv("CIMD_FETCH_PROXY", "")
	if client := newGitHubHTTPClient(); client != nil {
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
