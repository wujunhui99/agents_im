package observability

import (
	"net"
	"net/http"
	"strings"
)

// PrivateMetricsHandler serves the Prometheus registry only to in-cluster
// callers (issue #704 L6): /metrics stays on the pod for Prometheus scraping but
// the public ingress must not expose it.
//
// Two independent signals reject a public request:
//   - a non-empty X-Forwarded-For (every ingress hop appends the client), or
//   - a non-private / non-loopback RemoteAddr (a direct node-IP request bypasses
//     the ingress and therefore has no forwarded header).
//
// A Prometheus pod scraping the pod IP or Service IP has a cluster-private
// RemoteAddr (10.42.x/10.43.x k3s pod/service CIDRs, or another RFC 1918 range)
// and no X-Forwarded-For, so it still receives the full registry. Rejections are
// a bare 404: the public surface must not confirm that /metrics exists.
func PrivateMetricsHandler() http.HandlerFunc {
	metrics := MetricsHandler()
	return func(w http.ResponseWriter, r *http.Request) {
		if !IsPrivateMetricsRequest(r) {
			http.NotFound(w, r)
			return
		}
		metrics(w, r)
	}
}

// IsPrivateMetricsRequest reports whether a /metrics request may be served.
// It is exported so gateway readiness/route code and tests can assert the same
// boundary the handler enforces.
func IsPrivateMetricsRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	// An ingress-proxied request always carries the forwarded chain; a scrape
	// from inside the cluster never does.
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Real-Ip")) != "" {
		return false
	}
	return IsPrivateAddress(r.RemoteAddr)
}

// IsPrivateAddress accepts loopback, RFC 1918 and IPv6 ULA/link-local peers.
// An unparseable or missing address fails closed.
func IsPrivateAddress(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}
