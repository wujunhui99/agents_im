package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

// Client ID Metadata Document (CIMD) support.
//
// A CIMD client puts an HTTPS URL in `client_id`; the authorization server
// fetches that URL and treats the JSON document as the client's registration
// metadata. The document is authoritative (no local registration), so the
// fetch is treated as untrusted network input:
//
//   - https only, no userinfo, no fragment;
//   - the host must resolve to a public unicast address (SSRF guard). The check
//     runs at dial time on the address that is actually connected to, and
//     redirects are re-checked, so a DNS-rebinding/redirect chain cannot reach
//     loopback, link-local or private ranges;
//   - at most 3 redirects, all https;
//   - 5s per-fetch deadline, 64 KiB body cap, application/json only;
//   - cached for 5 minutes; any failure fails closed (never "assume valid").
//
// An optional outbound proxy (a Cloudflare Worker) can be configured for
// deployments whose egress cannot reach the document origin directly. The
// document still arrives as untrusted JSON; the proxy only changes transport.
const (
	cimdFetchTimeout     = 5 * time.Second
	cimdCacheTTL         = 5 * time.Minute
	cimdMaxDocumentBytes = 64 << 10
	cimdMaxRedirects     = 3

	// cimdFetchProxyEnv is an absolute https URL such as
	// https://cimd.example.xyz/fetch. Empty keeps the direct fetch path.
	cimdFetchProxyEnv = "CIMD_FETCH_PROXY"
	// cimdFetchSecretEnv is sent as X-CIMD-Secret to the proxy. Required when
	// the proxy is configured.
	cimdFetchSecretEnv = "CIMD_FETCH_SECRET"
)

var (
	// errCIMDInvalid marks a document that is syntactically fine but violates
	// the client metadata contract (client_id mismatch, bad redirect URI, ...).
	errCIMDInvalid = errors.New("client metadata document is not valid")
	// errCIMDUnavailable marks a document that could not be fetched/parsed.
	errCIMDUnavailable = errors.New("client metadata document is unavailable")
	// errCIMDForbiddenAddress marks an https target that resolves to a
	// non-public address.
	errCIMDForbiddenAddress = errors.New("client metadata document host is not a public address")
	// errCIMDProxyConfig marks an invalid proxy configuration. It fails closed:
	// the resolver never falls back to a direct fetch when a proxy is set.
	errCIMDProxyConfig = errors.New("client metadata document proxy is misconfigured")
)

// cimdDocument is the subset of RFC 7591 client metadata this server consumes
// from a Client ID Metadata Document.
type cimdDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
	ClientURI               string   `json:"client_uri"`
	LogoURI                 string   `json:"logo_uri"`
	SoftwareID              string   `json:"software_id"`
}

type cimdCacheEntry struct {
	client    store.Client
	expiresAt time.Time
}

// cimdResolver fetches and caches Client ID Metadata Documents. It is safe for
// concurrent use.
type cimdResolver struct {
	client      *http.Client
	proxy       *http.Client
	proxyURL    *url.URL
	proxySecret string
	// proxyErr is set when CIMD_FETCH_PROXY/CIMD_FETCH_SECRET are invalid.
	// Fetching fails closed instead of silently using the direct path.
	proxyErr   error
	ttl        time.Duration
	timeout    time.Duration
	now        func() time.Time
	isPublicIP func(net.IP) bool

	mu    sync.Mutex
	cache map[string]cimdCacheEntry
}

func newCIMDResolver() *cimdResolver {
	return newCIMDResolverWithProxy(os.Getenv(cimdFetchProxyEnv), os.Getenv(cimdFetchSecretEnv))
}

// newCIMDResolverWithProxy builds a resolver. An empty proxyURL keeps the
// existing direct-fetch behaviour; a non-empty but invalid configuration fails
// closed for every fetch rather than falling back to a direct connection.
func newCIMDResolverWithProxy(proxyURL, proxySecret string) *cimdResolver {
	resolver := &cimdResolver{
		client:     newSafeHTTPClient(),
		proxy:      newCIMDProxyHTTPClient(),
		ttl:        cimdCacheTTL,
		timeout:    cimdFetchTimeout,
		now:        time.Now,
		isPublicIP: isPublicIP,
		cache:      make(map[string]cimdCacheEntry),
	}

	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return resolver
	}
	parsed, err := url.Parse(proxyURL)
	switch {
	case err != nil:
		resolver.proxyErr = fmt.Errorf("%w: CIMD_FETCH_PROXY is not a valid URL", errCIMDProxyConfig)
	case parsed.Scheme != "https" || parsed.Host == "":
		resolver.proxyErr = fmt.Errorf("%w: CIMD_FETCH_PROXY must be an absolute https URL", errCIMDProxyConfig)
	case parsed.User != nil || parsed.Fragment != "":
		resolver.proxyErr = fmt.Errorf("%w: CIMD_FETCH_PROXY must not contain userinfo or a fragment", errCIMDProxyConfig)
	case strings.TrimSpace(proxySecret) == "":
		resolver.proxyErr = fmt.Errorf("%w: CIMD_FETCH_SECRET is required when CIMD_FETCH_PROXY is set", errCIMDProxyConfig)
	default:
		resolver.proxyURL = parsed
		resolver.proxySecret = proxySecret
	}
	return resolver
}

// isCIMDClientID reports whether clientID is an absolute HTTPS URL: the only
// shape the CIMD specification allows (no userinfo, no fragment).
func isCIMDClientID(clientID string) bool {
	parsed, err := url.Parse(strings.TrimSpace(clientID))
	if err != nil {
		return false
	}
	return parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.Fragment == ""
}

// Resolve returns the client metadata for a CIMD client_id, using the short
// lived cache when possible.
func (r *cimdResolver) Resolve(ctx context.Context, clientID string) (store.Client, error) {
	clientID = strings.TrimSpace(clientID)
	if !isCIMDClientID(clientID) {
		return store.Client{}, fmt.Errorf("%w: client_id must be an https URL", errCIMDInvalid)
	}
	if cached, ok := r.cached(clientID); ok {
		return cached, nil
	}
	doc, err := r.fetch(ctx, clientID)
	if err != nil {
		return store.Client{}, err
	}
	client, err := clientFromCIMD(clientID, doc)
	if err != nil {
		return store.Client{}, err
	}
	r.store(clientID, client)
	return client, nil
}

func (r *cimdResolver) cached(clientID string) (store.Client, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[clientID]
	if !ok || !r.now().UTC().Before(entry.expiresAt) {
		return store.Client{}, false
	}
	return cloneClient(entry.client), true
}

func (r *cimdResolver) store(clientID string, client store.Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cache[clientID] = cimdCacheEntry{
		client:    cloneClient(client),
		expiresAt: r.now().UTC().Add(r.ttl),
	}
}

func cloneClient(client store.Client) store.Client {
	copied := client
	copied.RedirectURIs = append([]string(nil), client.RedirectURIs...)
	copied.GrantTypes = append([]string(nil), client.GrantTypes...)
	return copied
}

func (r *cimdResolver) fetch(ctx context.Context, clientID string) (*cimdDocument, error) {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = cimdFetchTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	switch {
	case r.proxyErr != nil:
		// A configured-but-invalid proxy must never degrade into a direct
		// fetch: that would bypass the operator's egress/trust decision.
		return nil, fmt.Errorf("%w: %v", errCIMDUnavailable, r.proxyErr)
	case r.proxyURL != nil:
		return r.fetchThroughProxy(ctx, clientID)
	default:
		return r.fetchDirect(ctx, clientID)
	}
}

// fetchDirect performs the pre-existing direct fetch. The hardened client
// enforces the SSRF guard at dial time and re-checks redirects.
func (r *cimdResolver) fetchDirect(ctx context.Context, clientID string) (*cimdDocument, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", errCIMDInvalid, err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errCIMDUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", errCIMDUnavailable, response.StatusCode)
	}
	return readCIMDDocument(response)
}

// fetchThroughProxy asks the configured proxy to fetch clientID:
//
//	GET {proxy}?url=<url.QueryEscape(clientID)>
//	X-CIMD-Secret: <shared secret>
//
// Everything the proxy returns is still untrusted input: status, content type
// and size are validated exactly like a direct response, and the document then
// goes through the same clientFromCIMD checks.
func (r *cimdResolver) fetchThroughProxy(ctx context.Context, clientID string) (*cimdDocument, error) {
	target := *r.proxyURL
	query := target.Query()
	query.Set("url", clientID)
	target.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build proxy request: %v", errCIMDInvalid, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-CIMD-Secret", r.proxySecret)

	response, err := r.proxy.Do(request)
	if err != nil {
		// Never include the request headers here: they carry the shared secret.
		return nil, fmt.Errorf("%w: proxy request failed: %v", errCIMDUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%w: proxy status %d", errCIMDUnavailable, response.StatusCode)
	}
	return readCIMDDocument(response)
}

// readCIMDDocument validates the transport-level shape of a metadata response
// and decodes it. It is shared by the direct and proxy paths so both enforce
// the same content-type, size and JSON contract.
func readCIMDDocument(response *http.Response) (*cimdDocument, error) {
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return nil, fmt.Errorf("%w: content type must be application/json", errCIMDInvalid)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, cimdMaxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %v", errCIMDUnavailable, err)
	}
	if len(body) > cimdMaxDocumentBytes {
		return nil, fmt.Errorf("%w: document exceeds %d bytes", errCIMDInvalid, cimdMaxDocumentBytes)
	}
	var doc cimdDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode json: %v", errCIMDInvalid, err)
	}
	return &doc, nil
}

// clientFromCIMD validates the document and projects it into the same Client
// shape a registered client has.
func clientFromCIMD(clientID string, doc *cimdDocument) (store.Client, error) {
	if strings.TrimSpace(doc.ClientID) != clientID {
		return store.Client{}, fmt.Errorf("%w: client_id must equal the document URL", errCIMDInvalid)
	}
	// CIMD clients are public clients: there is nowhere to put a secret.
	authMethod := strings.TrimSpace(doc.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = store.AuthMethodNone
	}
	if authMethod != store.AuthMethodNone {
		return store.Client{}, fmt.Errorf("%w: token_endpoint_auth_method must be none", errCIMDInvalid)
	}

	grantTypes := doc.GrantTypes
	if len(grantTypes) == 0 {
		grantTypes = []string{"authorization_code"}
	}
	hasAuthorizationCode := false
	for _, grantType := range grantTypes {
		switch grantType {
		case "authorization_code":
			hasAuthorizationCode = true
		case "refresh_token":
		default:
			return store.Client{}, fmt.Errorf("%w: unsupported grant_type %q", errCIMDInvalid, grantType)
		}
	}
	if !hasAuthorizationCode {
		return store.Client{}, fmt.Errorf("%w: grant_types must include authorization_code", errCIMDInvalid)
	}

	responseTypes := doc.ResponseTypes
	if len(responseTypes) == 0 {
		responseTypes = []string{"code"}
	}
	for _, responseType := range responseTypes {
		if responseType != "code" {
			return store.Client{}, fmt.Errorf("%w: unsupported response_type %q", errCIMDInvalid, responseType)
		}
	}

	if len(doc.RedirectURIs) == 0 {
		return store.Client{}, fmt.Errorf("%w: redirect_uris is required", errCIMDInvalid)
	}
	redirectURIs := make([]string, 0, len(doc.RedirectURIs))
	seen := make(map[string]struct{}, len(doc.RedirectURIs))
	for _, redirectURI := range doc.RedirectURIs {
		if !validRedirectURI(redirectURI) {
			return store.Client{}, fmt.Errorf("%w: redirect_uri %q must be https or loopback http", errCIMDInvalid, redirectURI)
		}
		if _, duplicate := seen[redirectURI]; duplicate {
			continue
		}
		seen[redirectURI] = struct{}{}
		redirectURIs = append(redirectURIs, redirectURI)
	}

	scopes, err := normalizeClientScopes(doc.Scope, scope.All)
	if err != nil {
		return store.Client{}, fmt.Errorf("%w: %v", errCIMDInvalid, err)
	}

	return store.Client{
		ClientID:                clientID,
		ClientName:              strings.TrimSpace(doc.ClientName),
		RedirectURIs:            redirectURIs,
		GrantTypes:              grantTypes,
		Scopes:                  scopes,
		TokenEndpointAuthMethod: store.AuthMethodNone,
		ClientURI:               strings.TrimSpace(doc.ClientURI),
		LogoURI:                 strings.TrimSpace(doc.LogoURI),
		SoftwareID:              strings.TrimSpace(doc.SoftwareID),
		Source:                  store.ClientSourceCIMD,
	}, nil
}

// normalizeClientScopes validates a client-declared scope string. An empty
// declaration falls back to fallback (all supported scopes): the per-Agent
// consent screen remains the gate for what an Agent actually grants.
func normalizeClientScopes(raw string, fallback []string) (string, error) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return scope.String(fallback), nil
	}
	cleaned := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if !scope.Registered(field) {
			return "", fmt.Errorf("unknown scope %q", field)
		}
		if _, duplicate := seen[field]; duplicate {
			continue
		}
		seen[field] = struct{}{}
		cleaned = append(cleaned, field)
	}
	return strings.Join(cleaned, " "), nil
}

// newSafeHTTPClient builds the hardened client used to fetch CIMD documents.
// Proxy is disabled on purpose: an environment proxy would make the dial-time
// address check inspect the proxy rather than the target.
func newSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: cimdFetchTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: %v", errCIMDForbiddenAddress, err)
			}
			ip := net.ParseIP(host)
			if ip == nil || !isPublicIP(ip) {
				return fmt.Errorf("%w: %s", errCIMDForbiddenAddress, address)
			}
			return nil
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   cimdFetchTimeout,
		ResponseHeaderTimeout: cimdFetchTimeout,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   cimdFetchTimeout,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= cimdMaxRedirects {
				return fmt.Errorf("%w: too many redirects", errCIMDUnavailable)
			}
			if request.URL.Scheme != "https" {
				return fmt.Errorf("%w: redirect must use https", errCIMDUnavailable)
			}
			return nil
		},
	}
}

// newCIMDProxyHTTPClient builds the client used only to reach the configured
// CIMD fetch proxy. The proxy host is operator-configured (not attacker
// controlled), so it uses ordinary DNS instead of the direct path's SSRF
// dialer. Redirects are not followed: a 3xx fails the fetch, so the shared
// secret is never forwarded to a different origin.
func newCIMDProxyHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: cimdFetchTimeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil, // explicit operator endpoint; no env proxy
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   cimdFetchTimeout,
		ResponseHeaderTimeout: cimdFetchTimeout,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   cimdFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// isPublicIP reports whether ip is usable as a CIMD document host. Anything
// that could reach the cluster/host network is rejected.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0: // 0.0.0.0/8 "this network"
			return false
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127: // 100.64.0.0/10 CGNAT
			return false
		case v4[0] == 192 && v4[1] == 0 && v4[2] == 0: // 192.0.0.0/24 IETF protocol assignments
			return false
		case v4[0] == 192 && v4[1] == 0 && v4[2] == 2: // 192.0.2.0/24 TEST-NET-1
			return false
		case v4[0] == 198 && (v4[1] == 18 || v4[1] == 19): // 198.18.0.0/15 benchmarking
			return false
		case v4[0] == 198 && v4[1] == 51 && v4[2] == 100: // 198.51.100.0/24 TEST-NET-2
			return false
		case v4[0] == 203 && v4[1] == 0 && v4[2] == 113: // 203.0.113.0/24 TEST-NET-3
			return false
		case v4[0] == 192 && v4[1] == 88 && v4[2] == 99: // 192.88.99.0/24 6to4 relay anycast
			return false
		case v4[0] >= 240: // 240.0.0.0/4 reserved + 255.255.255.255
			return false
		}
		return true
	}
	if len(ip) == net.IPv6len {
		if ip[0]&0xfe == 0xfc { // fc00::/7 unique local
			return false
		}
		if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 { // 2001:db8::/32
			return false
		}
	}
	return true
}
