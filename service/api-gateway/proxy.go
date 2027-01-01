package main

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// newDomainProxy builds the reverse proxy for one domain's HTTP service. The
// path is forwarded unchanged because domain services register the public
// /c/<domain> and /agent/<domain> paths themselves.
func newDomainProxy(name, rawURL string) (http.HandlerFunc, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("empty upstream URL")
	}
	target, err := url.Parse(trimmed)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("invalid upstream URL %q", rawURL)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		// Keep the original external Host. Domain handlers reconstruct public
		// origins and run same-origin checks from it; target.Host is only the
		// network destination. Rewriting Host broke /c/auth/logout (Origin vs
		// upstream host) and OAuth authorize redirects.
		domainhttp.ApplyTrustedHeaders(req.Header, req.Context())
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		log.Printf("domain proxy %s %s %s failed: %v", name, r.Method, r.URL.Path, proxyErr)
		response.WriteJSON(w, http.StatusBadGateway, string(apperror.CodeServiceUnavailable), "domain upstream unavailable", nil)
	}
	proxy.FlushInterval = 100 * time.Millisecond
	return proxy.ServeHTTP, nil
}
