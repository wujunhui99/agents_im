package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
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
		"email": {"agent@example.test"}, "password": {testPassword}, "consent": {"approve"},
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
		t.Fatalf("stored CIMD client = %+v", stored)
	}
	if !stored.HasRedirectURI(redirectURI) {
		t.Fatalf("stored redirect_uris = %v", stored.RedirectURIs)
	}

	// A wrong PKCE verifier fails closed.
	secondCode := env.authorizeClient(t, clientID, redirectURI, "mcp:message.read")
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
