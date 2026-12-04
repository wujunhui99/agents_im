package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func metricsRequest(remoteAddr string, headers map[string]string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.RemoteAddr = remoteAddr
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return req
}

func TestPrivateMetricsHandlerServesClusterScrape(t *testing.T) {
	for _, remoteAddr := range []string{
		"10.42.0.17:51234", // k3s pod CIDR
		"10.43.0.10:43120", // k3s service CIDR
		"127.0.0.1:9090",   // loopback scrape
		"172.16.4.9:40000",
	} {
		rec := httptest.NewRecorder()
		PrivateMetricsHandler().ServeHTTP(rec, metricsRequest(remoteAddr, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("remote %s: status = %d, want 200", remoteAddr, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "# HELP") {
			t.Fatalf("remote %s: metrics body missing helpers:\n%s", remoteAddr, rec.Body.String())
		}
	}
}

func TestPrivateMetricsHandlerHidesFromPublic(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
	}{
		{
			name:       "ingress forwarded public client",
			remoteAddr: "10.42.0.5:41234", // Traefik pod is private, but the hop is public
			headers:    map[string]string{"X-Forwarded-For": "203.0.113.7"},
		},
		{
			name:       "direct public node address",
			remoteAddr: "203.0.113.7:5555",
		},
		{
			name:       "real ip header",
			remoteAddr: "10.42.0.5:41234",
			headers:    map[string]string{"X-Real-Ip": "203.0.113.7"},
		},
		{
			name:       "unparseable address fails closed",
			remoteAddr: "not-an-address",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			PrivateMetricsHandler().ServeHTTP(rec, metricsRequest(tc.remoteAddr, tc.headers))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "# HELP") {
				t.Fatalf("public request leaked metrics:\n%s", rec.Body.String())
			}
		})
	}
}

func TestIsPrivateAddress(t *testing.T) {
	private := []string{"10.0.0.1:1", "192.168.1.2:1", "127.0.0.1:1", "[::1]:1", "172.20.0.2:1"}
	for _, addr := range private {
		if !IsPrivateAddress(addr) {
			t.Fatalf("IsPrivateAddress(%q) = false, want true", addr)
		}
	}
	public := []string{"8.8.8.8:53", "", "example.com:443", "203.0.113.9:443"}
	for _, addr := range public {
		if IsPrivateAddress(addr) {
			t.Fatalf("IsPrivateAddress(%q) = true, want false", addr)
		}
	}
}
