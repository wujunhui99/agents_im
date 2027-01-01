package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// cimdTestServer serves a Client ID Metadata Document at /client.json and
// counts fetches. The document can be changed between subtests.
func cimdTestServer(t *testing.T, doc func(selfURL string) any) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var fetches atomic.Int32
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		if r.URL.Path != "/client.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc(server.URL + "/client.json"))
	}))
	t.Cleanup(server.Close)
	return server, &fetches
}

func allowTestCIMDAddresses(env *testEnv, server *httptest.Server) {
	env.server.cimd.client = server.Client()
	env.server.cimd.isPublicIP = func(net.IP) bool { return true }
}

func TestCIMDClientEndToEnd(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "http://127.0.0.1:1455/callback"
	server, fetches := cimdTestServer(t, func(selfURL string) any {
		return map[string]any{
			"client_id":                  selfURL,
			"client_name":                "CIMD Test Client",
			"redirect_uris":              []string{redirectURI},
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
			"scope":                      "mcp:message.read",
			"software_id":                "cimd-test",
		}
	})
	allowTestCIMDAddresses(env, server)
	clientID := server.URL + "/client.json"

	// The authorize page resolves the document once and caches it.
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"mcp:message.read"},
		"state":                 {"cimd-state"},
		"code_challenge":        {testChallenge(t)},
		"code_challenge_method": {"S256"},
	}
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "CIMD Test Client") {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("document fetches after authorize GET = %d, want 1", got)
	}

	// The POST reuses the cached document.
	recorder := env.authorizePOST(t, query, url.Values{
		"consent":  {"approve"},
		"agent_id": {agentChoiceCreate},
	})
	if recorder.Code != http.StatusFound {
		t.Fatalf("authorize POST = %d body=%s", recorder.Code, recorder.Body.String())
	}
	location, _ := url.Parse(recorder.Header().Get("Location"))
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "cimd-state" {
		t.Fatalf("authorize redirect = %s", location)
	}

	// The token endpoint resolves the same client (cache hit) and accepts the
	// public client without a secret.
	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {testVerifier},
	}, false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("token exchange = %d body=%s", recorder.Code, recorder.Body.String())
	}
	body := decodeJSONResponse(t, recorder)
	claims, err := env.tokens.Validate(body["access_token"].(string))
	if err != nil {
		t.Fatalf("validate access token: %v", err)
	}
	if claims.ClientID != clientID || claims.Scope != "mcp:message.read" {
		t.Fatalf("claims = %+v", claims)
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("document fetches after token = %d, want 1 (cache)", got)
	}

	stored, err := env.store.FindClient(context.Background(), clientID)
	if err != nil {
		t.Fatalf("CIMD client metadata was not persisted: %v", err)
	}
	if stored.Source != store.ClientSourceCIMD || stored.AccountID != "" || !stored.IsPublic() {
		t.Fatalf("stored CIMD client = %+v, want source=cimd with empty global account_id", stored)
	}
	bound := env.store.boundAgentFor(env.humanAccountID, clientID)
	if bound == "" {
		t.Fatal("CIMD client has no per-owner agent binding")
	}
	if claims.UserID != env.store.accounts[bound].PublicID {
		t.Fatalf("claims subject = %q, want bound agent %q", claims.UserID, env.store.accounts[bound].PublicID)
	}
	if !stored.HasRedirectURI(redirectURI) {
		t.Fatalf("stored redirect_uris = %v", stored.RedirectURIs)
	}

	// A wrong PKCE verifier fails closed.
	secondCode := env.authorizeClientWithAgent(t, clientID, redirectURI, "mcp:message.read", env.store.accounts[bound].PublicID)
	recorder = env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {secondCode},
		"redirect_uri":  {redirectURI},
		"code_verifier": {strings.Repeat("y", 50)},
	}, false)
	if recorder.Code != http.StatusBadRequest || decodeJSONResponse(t, recorder)["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCIMDCacheExpires(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "http://127.0.0.1:1455/callback"
	server, fetches := cimdTestServer(t, func(selfURL string) any {
		return map[string]any{
			"client_id":     selfURL,
			"redirect_uris": []string{redirectURI},
		}
	})
	allowTestCIMDAddresses(env, server)
	clientID := server.URL + "/client.json"

	base := time.Now().UTC()
	env.server.cimd.now = func() time.Time { return base }
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"mcp:message.read"},
		"code_challenge":        {testChallenge(t)},
		"code_challenge_method": {"S256"},
	}
	if recorder := env.authorizeGET(t, query); recorder.Code != http.StatusOK {
		t.Fatalf("first authorize = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetches = %d, want 1", got)
	}

	// Still inside the 5 minute TTL: no refetch.
	env.server.cimd.now = func() time.Time { return base.Add(4 * time.Minute) }
	if recorder := env.authorizeGET(t, query); recorder.Code != http.StatusOK {
		t.Fatalf("cached authorize = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetches inside TTL = %d, want 1", got)
	}

	// Past the TTL the document is fetched again.
	env.server.cimd.now = func() time.Time { return base.Add(6 * time.Minute) }
	if recorder := env.authorizeGET(t, query); recorder.Code != http.StatusOK {
		t.Fatalf("expired authorize = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := fetches.Load(); got != 2 {
		t.Fatalf("fetches after TTL = %d, want 2", got)
	}
}

func TestCIMDRejectsInvalidDocuments(t *testing.T) {
	const redirectURI = "http://127.0.0.1:1455/callback"
	cases := []struct {
		name string
		doc  func(selfURL string) any
	}{
		{
			name: "client_id mismatch",
			doc: func(string) any {
				return map[string]any{
					"client_id":     "https://evil.example/client.json",
					"redirect_uris": []string{redirectURI},
				}
			},
		},
		{
			name: "confidential auth method",
			doc: func(selfURL string) any {
				return map[string]any{
					"client_id":                  selfURL,
					"redirect_uris":              []string{redirectURI},
					"token_endpoint_auth_method": "client_secret_basic",
				}
			},
		},
		{
			name: "non-loopback http redirect",
			doc: func(selfURL string) any {
				return map[string]any{
					"client_id":     selfURL,
					"redirect_uris": []string{"http://evil.example/callback"},
				}
			},
		},
		{
			name: "missing redirect_uris",
			doc: func(selfURL string) any {
				return map[string]any{"client_id": selfURL}
			},
		},
		{
			name: "unsupported grant",
			doc: func(selfURL string) any {
				return map[string]any{
					"client_id":     selfURL,
					"redirect_uris": []string{redirectURI},
					"grant_types":   []string{"client_credentials"},
				}
			},
		},
		{
			name: "unknown scope",
			doc: func(selfURL string) any {
				return map[string]any{
					"client_id":     selfURL,
					"redirect_uris": []string{redirectURI},
					"scope":         "mcp:root",
				}
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			env := newTestEnv(t)
			server, _ := cimdTestServer(t, testCase.doc)
			allowTestCIMDAddresses(env, server)
			clientID := server.URL + "/client.json"
			recorder := env.authorizeGET(t, url.Values{
				"response_type":         {"code"},
				"client_id":             {clientID},
				"redirect_uri":          {redirectURI},
				"scope":                 {"mcp:message.read"},
				"code_challenge":        {testChallenge(t)},
				"code_challenge_method": {"S256"},
			})
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("authorize = %d body=%s", recorder.Code, recorder.Body.String())
			}
			if strings.Contains(recorder.Header().Get("Location"), "code=") {
				t.Fatalf("must not redirect with a code: %s", recorder.Header().Get("Location"))
			}
		})
	}
}

func TestCIMDRejectsRedirectOutsideDocument(t *testing.T) {
	env := newTestEnv(t)
	server, _ := cimdTestServer(t, func(selfURL string) any {
		return map[string]any{
			"client_id":     selfURL,
			"redirect_uris": []string{"http://127.0.0.1:1455/callback"},
		}
	})
	allowTestCIMDAddresses(env, server)
	clientID := server.URL + "/client.json"

	recorder := env.authorizeGET(t, url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"http://127.0.0.1:9999/callback"},
		"scope":                 {"mcp:message.read"},
		"code_challenge":        {testChallenge(t)},
		"code_challenge_method": {"S256"},
	})
	if recorder.Code != http.StatusBadRequest || recorder.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect = %d location=%q", recorder.Code, recorder.Header().Get("Location"))
	}
}

func TestCIMDRejectsUnsafeTargets(t *testing.T) {
	env := newTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// http is not a CIMD client_id at all: it falls through to the normal
	// client lookup and must not be fetched.
	if _, err := env.server.cimd.Resolve(ctx, "http://example.com/client.json"); err == nil {
		t.Fatal("http client_id must be rejected")
	}
	// https on loopback is rejected by the SSRF guard before any connection.
	if _, err := env.server.cimd.Resolve(ctx, "https://127.0.0.1:1455/client.json"); err == nil {
		t.Fatal("loopback client_id must be rejected")
	}
	if _, err := env.server.cimd.Resolve(ctx, "https://localhost/client.json"); err == nil {
		t.Fatal("localhost client_id must be rejected")
	}
	if _, err := env.server.cimd.Resolve(ctx, "https://10.0.0.1/client.json"); err == nil {
		t.Fatal("private client_id must be rejected")
	}
}

func TestCIMDDocumentDefaultsAndValidation(t *testing.T) {
	const clientID = "https://client.example/client.json"
	doc := &cimdDocument{
		ClientID:     clientID,
		RedirectURIs: []string{"http://127.0.0.1:1455/callback", "http://127.0.0.1:1455/callback"},
	}
	client, err := clientFromCIMD(clientID, doc)
	if err != nil {
		t.Fatalf("clientFromCIMD: %v", err)
	}
	if client.TokenEndpointAuthMethod != store.AuthMethodNone || client.Source != store.ClientSourceCIMD {
		t.Fatalf("client = %+v", client)
	}
	if len(client.RedirectURIs) != 1 {
		t.Fatalf("redirect_uris = %v, want de-duplicated", client.RedirectURIs)
	}
	if len(client.GrantTypes) != 1 || client.GrantTypes[0] != "authorization_code" {
		t.Fatalf("grant_types = %v", client.GrantTypes)
	}
	if client.Scopes == "" {
		t.Fatal("scope must default to the supported scopes")
	}

	for name, mutate := range map[string]func(*cimdDocument){
		"mismatched client_id": func(doc *cimdDocument) { doc.ClientID = "https://other.example/client.json" },
		"secret auth method":   func(doc *cimdDocument) { doc.TokenEndpointAuthMethod = "client_secret_post" },
		"bad grant":            func(doc *cimdDocument) { doc.GrantTypes = []string{"implicit"} },
		"bad response type":    func(doc *cimdDocument) { doc.ResponseTypes = []string{"token"} },
		"no redirect":          func(doc *cimdDocument) { doc.RedirectURIs = nil },
		"bad redirect":         func(doc *cimdDocument) { doc.RedirectURIs = []string{"http://evil.example/cb"} },
	} {
		t.Run(name, func(t *testing.T) {
			copied := *doc
			copied.RedirectURIs = append([]string(nil), doc.RedirectURIs...)
			mutate(&copied)
			if _, err := clientFromCIMD(clientID, &copied); err == nil {
				t.Fatal("invalid document was accepted")
			}
		})
	}
}

func TestIsPublicIPRejectsInternalRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.10.0.1", "::1",
		"10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.1.1", "fe80::1",
		"0.0.0.0", "::", "255.255.255.255",
		"100.64.0.1", "198.18.0.1", "192.0.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1",
		"fc00::1", "fd12:3456::1", "2001:db8::1",
		"224.0.0.1", "ff02::1",
	}
	for _, raw := range blocked {
		if isPublicIP(net.ParseIP(raw)) {
			t.Fatalf("%s must not be treated as public", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		if !isPublicIP(net.ParseIP(raw)) {
			t.Fatalf("%s must be treated as public", raw)
		}
	}
	if isPublicIP(nil) {
		t.Fatal("nil IP must not be public")
	}
}

// --- Optional CIMD fetch proxy (Cloudflare Worker) -------------------------

type cimdProxyCall struct {
	method   string
	path     string
	rawQuery string
	target   string
	secret   string
}

type cimdProxyRecorder struct {
	mu    sync.Mutex
	calls []cimdProxyCall
	count atomic.Int32
}

func (r *cimdProxyRecorder) snapshot() []cimdProxyCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]cimdProxyCall(nil), r.calls...)
}

// newCIMDProxyServer starts a TLS server that behaves like the Worker:
// GET /fetch?url=<clientID> with X-CIMD-Secret. handler receives the decoded
// `url` query value so documents can echo the expected client_id.
func newCIMDProxyServer(t *testing.T, handler func(http.ResponseWriter, *http.Request, string)) (*httptest.Server, *cimdProxyRecorder) {
	t.Helper()
	recorder := &cimdProxyRecorder{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.URL.Query().Get("url")
		recorder.mu.Lock()
		recorder.calls = append(recorder.calls, cimdProxyCall{
			method:   r.Method,
			path:     r.URL.Path,
			rawQuery: r.URL.RawQuery,
			target:   target,
			secret:   r.Header.Get("X-CIMD-Secret"),
		})
		recorder.mu.Unlock()
		recorder.count.Add(1)
		handler(w, r, target)
	}))
	t.Cleanup(server.Close)
	return server, recorder
}

func proxyCIMDResolver(server *httptest.Server, secret string) *cimdResolver {
	resolver := newCIMDResolverWithProxy(server.URL+"/fetch", secret)
	resolver.proxy = server.Client()
	return resolver
}

func writeCIMDJSON(w http.ResponseWriter, doc any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func TestCIMDFetchThroughProxy(t *testing.T) {
	const (
		secret      = "worker-shared-secret"
		clientID    = "https://chatgpt.com/.well-known/oauth-client"
		redirectURI = "http://127.0.0.1:1455/callback"
	)
	server, recorder := newCIMDProxyServer(t, func(w http.ResponseWriter, _ *http.Request, target string) {
		writeCIMDJSON(w, map[string]any{
			"client_id":                  target,
			"client_name":                "Proxied Client",
			"redirect_uris":              []string{redirectURI},
			"token_endpoint_auth_method": "none",
			"scope":                      "mcp:message.read",
			"software_id":                "proxied-client",
		})
	})
	resolver := proxyCIMDResolver(server, secret)

	client, err := resolver.Resolve(context.Background(), clientID)
	if err != nil {
		t.Fatalf("resolve through proxy: %v", err)
	}
	if client.ClientID != clientID || client.ClientName != "Proxied Client" {
		t.Fatalf("client = %+v", client)
	}
	if client.Source != store.ClientSourceCIMD || client.TokenEndpointAuthMethod != store.AuthMethodNone {
		t.Fatalf("client source/auth = %+v", client)
	}
	if len(client.RedirectURIs) != 1 || client.RedirectURIs[0] != redirectURI {
		t.Fatalf("redirect_uris = %v", client.RedirectURIs)
	}
	if client.Scopes != "mcp:message.read" {
		t.Fatalf("scopes = %q", client.Scopes)
	}

	calls := recorder.snapshot()
	if len(calls) != 1 {
		t.Fatalf("proxy calls = %d, want 1", len(calls))
	}
	if got := calls[0]; got.method != http.MethodGet || got.path != "/fetch" || got.target != clientID || got.secret != secret {
		t.Fatalf("proxy call = %+v", got)
	}
	if want := "url=" + url.QueryEscape(clientID); calls[0].rawQuery != want {
		t.Fatalf("proxy raw query = %q, want %q", calls[0].rawQuery, want)
	}

	// The 5 minute cache is reused, so the proxy is not hit again.
	if _, err := resolver.Resolve(context.Background(), clientID); err != nil {
		t.Fatalf("cached resolve: %v", err)
	}
	if got := recorder.count.Load(); got != 1 {
		t.Fatalf("proxy calls after cache hit = %d, want 1", got)
	}
}

func TestCIMDFetchThroughProxyValidatesDocument(t *testing.T) {
	const (
		clientID    = "https://chatgpt.com/.well-known/oauth-client"
		redirectURI = "http://127.0.0.1:1455/callback"
	)
	cases := map[string]map[string]any{
		"client_id mismatch": {
			"client_id":     "https://evil.example/client.json",
			"redirect_uris": []string{redirectURI},
		},
		"confidential auth method": {
			"client_id":                  clientID,
			"redirect_uris":              []string{redirectURI},
			"token_endpoint_auth_method": "client_secret_basic",
		},
		"unknown scope": {
			"client_id":     clientID,
			"redirect_uris": []string{redirectURI},
			"scope":         "mcp:root",
		},
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			server, _ := newCIMDProxyServer(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
				writeCIMDJSON(w, doc)
			})
			resolver := proxyCIMDResolver(server, "secret")
			if _, err := resolver.Resolve(context.Background(), clientID); err == nil {
				t.Fatal("invalid document served through the proxy was accepted")
			}
		})
	}
}

func TestCIMDProxyAuthorizeUsesDocument(t *testing.T) {
	env := newTestEnv(t)
	const (
		clientID    = "https://chatgpt.com/.well-known/oauth-client"
		redirectURI = "http://127.0.0.1:1455/callback"
	)
	server, recorder := newCIMDProxyServer(t, func(w http.ResponseWriter, _ *http.Request, target string) {
		writeCIMDJSON(w, map[string]any{
			"client_id":                  target,
			"client_name":                "Proxied Authorize Client",
			"redirect_uris":              []string{redirectURI},
			"token_endpoint_auth_method": "none",
			"scope":                      "mcp:message.read",
		})
	})
	env.server.cimd = proxyCIMDResolver(server, "secret")

	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"mcp:message.read"},
		"state":                 {"proxy-state"},
		"code_challenge":        {testChallenge(t)},
		"code_challenge_method": {"S256"},
	}
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Proxied Authorize Client") {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	if got := recorder.count.Load(); got != 1 {
		t.Fatalf("proxy calls = %d, want 1", got)
	}

	// The document's redirect_uris remain a whitelist in proxy mode.
	query.Set("redirect_uri", "http://127.0.0.1:9999/callback")
	rejected := env.authorizeGET(t, query)
	if rejected.Code != http.StatusBadRequest || rejected.Header().Get("Location") != "" {
		t.Fatalf("unlisted redirect = %d location=%q", rejected.Code, rejected.Header().Get("Location"))
	}
}

func TestCIMDFetchThroughProxyRejectsBadResponses(t *testing.T) {
	const (
		secret   = "do-not-leak-this-secret"
		clientID = "https://chatgpt.com/.well-known/oauth-client"
	)
	cases := []struct {
		name    string
		handler func(http.ResponseWriter)
	}{
		{
			name: "non 2xx",
			handler: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadGateway)
			},
		},
		{
			name: "non json",
			handler: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte(`{"client_id":"` + clientID + `"}`))
			},
		},
		{
			name: "oversized",
			handler: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(strings.Repeat("x", cimdMaxDocumentBytes+1)))
			},
		},
		{
			name: "malformed json",
			handler: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{`))
			},
		},
		{
			name: "redirect",
			handler: func(w http.ResponseWriter) {
				w.Header().Set("Location", "https://elsewhere.example/client.json")
				w.WriteHeader(http.StatusFound)
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server, recorder := newCIMDProxyServer(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
				testCase.handler(w)
			})
			resolver := proxyCIMDResolver(server, secret)
			_, err := resolver.Resolve(context.Background(), clientID)
			if err == nil {
				t.Fatal("bad proxy response was accepted")
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked the shared secret: %v", err)
			}
			if got := recorder.count.Load(); got != 1 {
				t.Fatalf("proxy calls = %d, want 1", got)
			}
		})
	}
}

func TestCIMDFetchThroughProxyTimesOut(t *testing.T) {
	server, _ := newCIMDProxyServer(t, func(_ http.ResponseWriter, r *http.Request, _ string) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	resolver := proxyCIMDResolver(server, "secret")
	resolver.timeout = 200 * time.Millisecond

	start := time.Now()
	_, err := resolver.Resolve(context.Background(), "https://chatgpt.com/.well-known/oauth-client")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("slow proxy did not fail the fetch")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("proxy timeout took %v, want ~200ms", elapsed)
	}
}

func TestCIMDProxyConfiguration(t *testing.T) {
	const valid = "https://cimd.example.xyz/fetch"
	cases := []struct {
		name      string
		proxy     string
		secret    string
		wantErr   bool
		wantProxy bool
	}{
		{name: "direct by default"},
		{name: "direct ignores secret", secret: "unused"},
		{name: "valid", proxy: valid, secret: "shared", wantProxy: true},
		{name: "http is rejected", proxy: "http://cimd.example.xyz/fetch", secret: "shared", wantErr: true},
		{name: "missing secret", proxy: valid, wantErr: true},
		{name: "userinfo is rejected", proxy: "https://user:pass@cimd.example.xyz/fetch", secret: "shared", wantErr: true},
		{name: "fragment is rejected", proxy: valid + "#fragment", secret: "shared", wantErr: true},
		{name: "relative URL is rejected", proxy: "/fetch", secret: "shared", wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resolver := newCIMDResolverWithProxy(testCase.proxy, testCase.secret)
			if gotErr := resolver.proxyErr != nil; gotErr != testCase.wantErr {
				t.Fatalf("proxyErr = %v, want error=%v", resolver.proxyErr, testCase.wantErr)
			}
			if gotProxy := resolver.proxyURL != nil; gotProxy != testCase.wantProxy {
				t.Fatalf("proxyURL = %v, want set=%v", resolver.proxyURL, testCase.wantProxy)
			}
			if testCase.wantProxy && resolver.proxySecret != testCase.secret {
				t.Fatalf("proxySecret = %q", resolver.proxySecret)
			}
		})
	}
}

func TestCIMDProxyMisconfigurationFailsClosed(t *testing.T) {
	resolver := newCIMDResolverWithProxy("http://insecure.example/fetch", "secret")
	var directCalls atomic.Int32
	resolver.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		directCalls.Add(1)
		return nil, errors.New("direct fetch must not run")
	})}

	if _, err := resolver.Resolve(context.Background(), "https://chatgpt.com/.well-known/oauth-client"); err == nil {
		t.Fatal("misconfigured proxy did not fail the fetch")
	}
	if got := directCalls.Load(); got != 0 {
		t.Fatalf("direct fetches = %d, want 0 (fail closed)", got)
	}
}

func TestCIMDProxyEnvWiring(t *testing.T) {
	t.Setenv(cimdFetchProxyEnv, "https://cimd.example.xyz/fetch")
	t.Setenv(cimdFetchSecretEnv, "env-secret")

	resolver := newCIMDResolver()
	if resolver.proxyErr != nil {
		t.Fatalf("proxyErr = %v", resolver.proxyErr)
	}
	if resolver.proxyURL == nil || resolver.proxyURL.String() != "https://cimd.example.xyz/fetch" {
		t.Fatalf("proxyURL = %v", resolver.proxyURL)
	}
	if resolver.proxySecret != "env-secret" {
		t.Fatalf("proxySecret = %q", resolver.proxySecret)
	}

	t.Setenv(cimdFetchProxyEnv, "")
	t.Setenv(cimdFetchSecretEnv, "")
	direct := newCIMDResolver()
	if direct.proxyURL != nil || direct.proxyErr != nil {
		t.Fatalf("empty env must keep direct mode: url=%v err=%v", direct.proxyURL, direct.proxyErr)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCIMDSameClientTwoHumansGetDistinctAgents(t *testing.T) {
	env := newTestEnv(t)
	const redirectURI = "http://127.0.0.1:1455/callback"
	server, _ := cimdTestServer(t, func(selfURL string) any {
		return map[string]any{
			"client_id":                  selfURL,
			"client_name":                "Shared CIMD Client",
			"redirect_uris":              []string{redirectURI},
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
			"scope":                      "mcp:message.read",
		}
	})
	allowTestCIMDAddresses(env, server)
	clientID := server.URL + "/client.json"

	env.addHumanSession(t, "9101", "hum_IIIIIIIIIIIIIIIIIIIIII", "first-cimd@example.test")
	firstCode := env.authorizeClient(t, clientID, redirectURI, "mcp:message.read")
	firstAgentID := env.store.boundAgentFor("9101", clientID)
	if firstAgentID == "" {
		t.Fatal("first human has no CIMD agent binding")
	}
	firstToken := env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {firstCode},
		"redirect_uri":  {redirectURI},
		"code_verifier": {testVerifier},
	}, false)
	if firstToken.Code != http.StatusOK {
		t.Fatalf("first token = %d body=%s", firstToken.Code, firstToken.Body.String())
	}
	firstClaims, err := env.tokens.Validate(decodeJSONResponse(t, firstToken)["access_token"].(string))
	if err != nil {
		t.Fatalf("validate first token: %v", err)
	}
	if firstClaims.UserID != env.store.accounts[firstAgentID].PublicID || firstClaims.ActSubject != "hum_IIIIIIIIIIIIIIIIIIIIII" {
		t.Fatalf("first claims = %+v", firstClaims)
	}

	env.addHumanSession(t, "9102", "hum_JJJJJJJJJJJJJJJJJJJJJJ", "second-cimd@example.test")
	secondCode := env.authorizeClient(t, clientID, redirectURI, "mcp:message.read")
	secondAgentID := env.store.boundAgentFor("9102", clientID)
	if secondAgentID == "" || secondAgentID == firstAgentID {
		t.Fatalf("second human CIMD binding = %q, first = %q; want distinct owned agents", secondAgentID, firstAgentID)
	}
	if owner := env.store.agentOwners[secondAgentID]; owner != "9102" {
		t.Fatalf("second CIMD agent owner = %q, want 9102", owner)
	}
	secondToken := env.tokenRequest(t, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {secondCode},
		"redirect_uri":  {redirectURI},
		"code_verifier": {testVerifier},
	}, false)
	if secondToken.Code != http.StatusOK {
		t.Fatalf("second token = %d body=%s", secondToken.Code, secondToken.Body.String())
	}
	secondClaims, err := env.tokens.Validate(decodeJSONResponse(t, secondToken)["access_token"].(string))
	if err != nil {
		t.Fatalf("validate second token: %v", err)
	}
	if secondClaims.UserID != env.store.accounts[secondAgentID].PublicID || secondClaims.ActSubject != "hum_JJJJJJJJJJJJJJJJJJJJJJ" {
		t.Fatalf("second claims = %+v", secondClaims)
	}
	if firstClaims.UserID == secondClaims.UserID {
		t.Fatal("two humans authorizing the same CIMD client got the same Agent subject")
	}
	if got := env.store.clients[clientID].AccountID; got != "" {
		t.Fatalf("CIMD client wrote global oauth_clients.account_id=%q", got)
	}

	env.addHumanSession(t, "9101", "hum_IIIIIIIIIIIIIIIIIIIIII", "first-cimd@example.test")
	env.authorizeClientWithAgent(t, clientID, redirectURI, "mcp:message.read", env.store.accounts[firstAgentID].PublicID)
	if got := env.store.boundAgentFor("9101", clientID); got != firstAgentID {
		t.Fatalf("first human re-auth rebound CIMD client to %q, want %q", got, firstAgentID)
	}
	if got := len(env.agentsOwnedBy("9101")); got != 1 {
		t.Fatalf("first human owns %d agents after re-auth, want 1", got)
	}
}
