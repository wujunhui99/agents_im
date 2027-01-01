package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
)

type capturedUpstreamRequest struct {
	host           string
	path           string
	forwardedProto string
	spoofedUserID  string
	sameOrigin     bool
}

func newOriginCheckingUpstream(t *testing.T) (*httptest.Server, <-chan capturedUpstreamRequest) {
	t.Helper()
	seen := make(chan capturedUpstreamRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sameOrigin := gatewayauth.SameOriginRequest(r)
		seen <- capturedUpstreamRequest{
			host:           r.Host,
			path:           r.URL.Path,
			forwardedProto: r.Header.Get("X-Forwarded-Proto"),
			spoofedUserID:  r.Header.Get(domainhttp.HeaderUserID),
			sameOrigin:     sameOrigin,
		}
		if !sameOrigin {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":"OK","message":"ok","data":{"logged_out":true}}`)
	}))
	t.Cleanup(server.Close)
	return server, seen
}

func TestDomainProxyPreservesExternalHostForSameOriginChecks(t *testing.T) {
	upstream, seen := newOriginCheckingUpstream(t)
	proxy, err := newDomainProxy("auth", upstream.URL)
	if err != nil {
		t.Fatalf("newDomainProxy: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://agtim.io/c/auth/logout", strings.NewReader("{}"))
	req.Host = "agtim.io"
	req.Header.Set("Origin", "https://agtim.io")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set(domainhttp.HeaderUserID, "spoofed-user")

	proxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("proxy status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := <-seen
	if got.host != "agtim.io" {
		t.Fatalf("upstream Host = %q, want agtim.io", got.host)
	}
	if got.path != "/c/auth/logout" {
		t.Fatalf("upstream path = %q, want /c/auth/logout", got.path)
	}
	if !got.sameOrigin {
		t.Fatal("upstream same-origin check failed for a same-origin browser request")
	}
	if got.forwardedProto != "https" {
		t.Fatalf("upstream X-Forwarded-Proto = %q, want https", got.forwardedProto)
	}
	if got.spoofedUserID != "" {
		t.Fatalf("upstream received spoofed identity header %q", got.spoofedUserID)
	}
}

func TestDomainProxyStillRejectsCrossOriginRequests(t *testing.T) {
	upstream, seen := newOriginCheckingUpstream(t)
	proxy, err := newDomainProxy("auth", upstream.URL)
	if err != nil {
		t.Fatalf("newDomainProxy: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://agtim.io/c/auth/logout", strings.NewReader("{}"))
	req.Host = "agtim.io"
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	proxy(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("proxy status = %d, want 403", rec.Code)
	}
	got := <-seen
	if got.host != "agtim.io" {
		t.Fatalf("upstream Host = %q, want agtim.io", got.host)
	}
	if got.sameOrigin {
		t.Fatal("cross-origin request passed the upstream same-origin check")
	}
}
