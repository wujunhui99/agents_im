package llmprobe

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// newTestProber points https://api.deepseek.com at a loopback httptest server so
// the SSRF guard is exercised against a public hostname, not a 127.0.0.1 URL.
func newTestProber(t *testing.T, handler http.Handler) (*HTTPProber, string) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test server only
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, endpoint.Host)
		},
	}}
	return &HTTPProber{Client: client}, "https://api.deepseek.com"
}

func TestListModelsParsesSortsAndDefaults(t *testing.T) {
	prober, baseURL := newTestProber(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("path = %q, want /models", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test-key" {
			t.Errorf("authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"deepseek-reasoner"},{"id":"deepseek-chat"},{"id":"deepseek-chat"},{"id":""}]}`))
	}))

	result, err := prober.ListModels(context.Background(), baseURL, "sk-test-key")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if strings.Join(result.Models, ",") != "deepseek-chat,deepseek-reasoner" {
		t.Fatalf("models = %v", result.Models)
	}
	if result.DefaultModel != "deepseek-chat" {
		t.Fatalf("default = %q", result.DefaultModel)
	}
}

func TestListModelsMapsStatusWithoutEchoingBodyOrKey(t *testing.T) {
	prober, baseURL := newTestProber(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid key sk-test-key"}`))
	}))

	_, err := prober.ListModels(context.Background(), baseURL, "sk-test-key")
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v, want StatusError 401", err)
	}
	if strings.Contains(err.Error(), "sk-test-key") {
		t.Fatal("error must not echo the API key")
	}
}

func TestModelsEndpointRejectsUnsafeURLs(t *testing.T) {
	for _, base := range []string{
		"http://api.deepseek.com",
		"https://localhost",
		"https://127.0.0.1",
		"https://169.254.169.254",
		"https://10.0.0.1",
		"https://user:pass@api.deepseek.com",
	} {
		if _, err := modelsEndpoint(base); !errors.Is(err, ErrInvalidBaseURL) {
			t.Errorf("modelsEndpoint(%q) err = %v, want ErrInvalidBaseURL", base, err)
		}
	}
	endpoint, err := modelsEndpoint("https://api.deepseek.com/v1/")
	if err != nil {
		t.Fatal(err)
	}
	if endpoint != "https://api.deepseek.com/v1/models" {
		t.Fatalf("endpoint = %q", endpoint)
	}
}

func TestListModelsRejectsEmptyPayload(t *testing.T) {
	prober, baseURL := newTestProber(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	if _, err := prober.ListModels(context.Background(), baseURL, "sk-test-key"); err == nil {
		t.Fatal("empty model list must be an error")
	}
}
