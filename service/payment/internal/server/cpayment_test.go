package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	subscriptionbff "github.com/wujunhui99/agents_im/service/payment/internal/http/subscriptionbff"
	mailpayhttp "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/httpapi"
	subscriptionhttp "github.com/wujunhui99/agents_im/service/payment/internal/subscription/httpapi"
	subprovider "github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
	topuphttp "github.com/wujunhui99/agents_im/service/payment/internal/topup/httpapi"
	topupmoney "github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	topuppayment "github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	topupprovider "github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	topupstore "github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc"
)

const (
	testBFFUserID       = "usr_human"
	testBFFPublicUserID = "hum_human"
	testBFFSubToken     = "test-subscription-token"
	testBFFMailboxToken = "test-mailbox-token"
)

type fakeBFFUserRPC struct {
	userclient.User
	user  *userpb.UserEntity
	calls int
}

func (f *fakeBFFUserRPC) GetUserByID(_ context.Context, _ *userpb.GetUserByIDRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	f.calls++
	return &userpb.UserResponse{User: f.user}, nil
}

type fakeBFFAgentOwners struct {
	agentownersv1.AgentOwnersClient
	calls int
}

func (f *fakeBFFAgentOwners) ListOwnedAgents(context.Context, *agentownersv1.ListOwnedAgentsRequest, ...grpc.CallOption) (*agentownersv1.ListOwnedAgentsResponse, error) {
	f.calls++
	return &agentownersv1.ListOwnedAgentsResponse{QuotaUsed: 2, QuotaLimit: 30}, nil
}

type bffUpstreamCall struct {
	method        string
	path          string
	query         string
	authorization string
	body          []byte
}

type fakeBFFUpstream struct {
	calls []bffUpstreamCall
}

func (f *fakeBFFUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.calls = append(f.calls, bffUpstreamCall{
		method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
		authorization: r.Header.Get("Authorization"), body: raw,
	})
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/internal/subscription/catalog":
		_, _ = io.WriteString(w, `{"currency":"USD","plans":[{"code":"plus","name":"Plus"}]}`)
	case "/internal/subscription/subscription":
		_, _ = io.WriteString(w, `{"subscription":{"id":"ssub_abc","plan":"plus","status":"active"}}`)
	case "/internal/subscription/checkout":
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"subscription":{"id":"ssub_new","plan":"plus","status":"pending"},"checkout_url":"https://creem.test/checkout/1"}`)
	case "/internal/subscription/upgrade", "/internal/subscription/cancel", "/internal/subscription/resume":
		_, _ = io.WriteString(w, `{"subscription":{"id":"ssub_abc","plan":"max","status":"active"}}`)
	case "/internal/subscription/portal":
		_, _ = io.WriteString(w, `{"url":"https://creem.test/portal/1"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"NOT_FOUND","message":"not found"}}`)
	}
}

func (f *fakeBFFUpstream) last(t *testing.T) bffUpstreamCall {
	t.Helper()
	if len(f.calls) == 0 {
		t.Fatal("subscription upstream was not called")
	}
	return f.calls[len(f.calls)-1]
}

func mailboxQuotaHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/internal/owner-plan/quota" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"owner_account_id":"hum_human","plan":{"seats":27,"status":"active"},"quota":{"base_quantity":3,"purchased_quantity":0,"used_quantity":4,"service_capacity":30,"available_quantity":26,"over_quota":0}}`)
}

func newBFFTestContext(t *testing.T) (*subscriptionbff.ServiceContext, *fakeBFFUpstream, *fakeBFFUserRPC, *fakeBFFAgentOwners, *httptest.Server) {
	t.Helper()
	sub := &fakeBFFUpstream{}
	subSrv := httptest.NewServer(sub)
	t.Cleanup(subSrv.Close)
	mailboxSrv := httptest.NewServer(http.HandlerFunc(mailboxQuotaHandler))
	t.Cleanup(mailboxSrv.Close)
	users := &fakeBFFUserRPC{user: &userpb.UserEntity{
		UserId: testBFFUserID, PublicUserId: testBFFPublicUserID,
		Email: "alice@example.test", AccountType: "user",
	}}
	owners := &fakeBFFAgentOwners{}
	bff := subscriptionbff.NewServiceContext(subscriptionbff.Config{
		SubscriptionURL:   subSrv.URL,
		SubscriptionToken: testBFFSubToken,
		MailboxURL:        mailboxSrv.URL,
		MailboxToken:      testBFFMailboxToken,
	}, users, owners)
	return bff, sub, users, owners, mailboxSrv
}

type capturingSubscriptionApp struct {
	subscriptionStub
	raw         []byte
	signature   string
	contentType string
}

func (c *capturingSubscriptionApp) ParseWebhook(raw []byte, headers http.Header) subprovider.WebhookResult {
	c.raw = append([]byte(nil), raw...)
	c.signature = headers.Get("creem-signature")
	c.contentType = headers.Get("Content-Type")
	return subprovider.WebhookResult{OK: true, Ignored: true}
}

func newCPaymentTestServer(t *testing.T, bff *subscriptionbff.ServiceContext, subApp subscriptionhttp.Application) (http.Handler, *topupRepo) {
	t.Helper()
	if subApp == nil {
		subApp = subscriptionStub{}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mailpayAPI := mailpayhttp.New(mailpayStub{}, pingOK, mailpayhttp.Options{InternalToken: "mailpay-token", Logger: log.Default()})
	subscriptionAPI := subscriptionhttp.New(subApp, pingOK, subscriptionhttp.Options{InternalToken: "subscription-token"})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "provider"), []byte("creem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy"), []byte("single"), 0o600); err != nil {
		t.Fatal(err)
	}
	router := topupprovider.NewRouter(map[topupprovider.Name]topupprovider.Provider{topupprovider.NameCreem: topupProvider{}}, dir, "", topupprovider.NameWaffo)
	rate, err := topupmoney.ParseRate("6.70")
	if err != nil {
		t.Fatal(err)
	}
	repo := newTopupRepo()
	svc := topuppayment.NewService(topuppayment.Options{
		Repo: repo, Router: router, Credit: topupCredit{},
		PointsPerUSD: 200, MaxTopupUSD: 500, USDToCNY: rate, CheckoutExpiresSeconds: 7200,
		SuccessURLUAT: "https://uat.agtim.xyz/me/credit", SuccessURLProd: "https://agtim.xyz/me/credit",
		Logger: logger,
	})
	topupAPI := topuphttp.New(svc, []string{"https://uat.agtim.xyz"}, "test", logger)
	topupAPI.SetPing(pingOK)
	handler := New(Modules{
		Mailpay: mailpayAPI, Subscription: subscriptionAPI, Topup: topupAPI,
		SubscriptionBFF: bff,
		TopupHealth:     func() any { return svc.Health("test") }, Logger: logger,
	}, Options{CORSOrigins: []string{"https://uat.agtim.xyz"}, Logger: logger}).Handler()
	return handler, repo
}

func doCPRequest(handler http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func gatewayHumanHeaders() map[string]string {
	return map[string]string{
		"X-Agents-User-Id":        testBFFUserID,
		"X-Agents-Public-User-Id": testBFFPublicUserID,
		"X-Agents-Account-Type":   "user",
	}
}

func TestCPaymentSubscriptionBFFRoutesUseGatewayTrustedIdentity(t *testing.T) {
	bff, sub, users, owners, mailboxSrv := newBFFTestContext(t)
	handler, _ := newCPaymentTestServer(t, bff, nil)

	// Plans is public and proxies the catalog without touching identity.
	rec := doCPRequest(handler, http.MethodGet, "/c/payment/subscription/plans", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"currency":"USD"`) || !strings.Contains(rec.Body.String(), `"code":"OK"`) {
		t.Fatalf("plans = %d %s", rec.Code, rec.Body.String())
	}
	if users.calls != 0 || owners.calls != 0 {
		t.Fatalf("public plans must not resolve identity: users=%d agents=%d", users.calls, owners.calls)
	}
	call := sub.last(t)
	if call.method != http.MethodGet || call.path != "/internal/subscription/catalog" || call.authorization != "Bearer "+testBFFSubToken {
		t.Fatalf("catalog upstream call = %+v", call)
	}
	if strings.Contains(rec.Body.String(), testBFFSubToken) {
		t.Fatalf("internal subscription token leaked to browser response")
	}

	// Missing gateway claims are rejected, never treated as an anonymous success.
	rec = doCPRequest(handler, http.MethodGet, "/c/payment/subscription", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated subscription = %d %s", rec.Code, rec.Body.String())
	}
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/subscription/checkout", `{"plan":"plus"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated checkout = %d %s", rec.Code, rec.Body.String())
	}
	// Agent claims are forbidden for the human-only BFF routes.
	agentHeaders := map[string]string{
		"X-Agents-User-Id":        testBFFUserID,
		"X-Agents-Public-User-Id": "agt_token",
		"X-Agents-Account-Type":   "agent",
	}
	rec = doCPRequest(handler, http.MethodGet, "/c/payment/subscription", "", agentHeaders)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent subscription = %d %s", rec.Code, rec.Body.String())
	}

	// Gateway headers are restored into context by domainhttp.TrustedIdentity.
	rec = doCPRequest(handler, http.MethodGet, "/c/payment/subscription", "", gatewayHumanHeaders())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"subscription"`) || !strings.Contains(rec.Body.String(), `"usage"`) {
		t.Fatalf("get subscription = %d %s", rec.Code, rec.Body.String())
	}
	call = sub.last(t)
	if call.path != "/internal/subscription/subscription" || !strings.Contains(call.query, "owner_account_id="+testBFFPublicUserID) || call.authorization != "Bearer "+testBFFSubToken {
		t.Fatalf("get subscription upstream call = %+v", call)
	}
	if users.calls != 1 || owners.calls != 1 {
		t.Fatalf("identity calls = users:%d owners:%d, want 1 each", users.calls, owners.calls)
	}
	if strings.Contains(rec.Body.String(), testBFFSubToken) || strings.Contains(rec.Body.String(), testBFFMailboxToken) {
		t.Fatalf("internal token leaked to browser response")
	}
	_ = mailboxSrv

	// Checkout derives owner id and email from identity, ignores no client fields.
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/subscription/checkout", `{"plan":"plus"}`, gatewayHumanHeaders())
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "https://creem.test/checkout/1") {
		t.Fatalf("checkout = %d %s", rec.Code, rec.Body.String())
	}
	call = sub.last(t)
	if call.method != http.MethodPost || call.path != "/internal/subscription/checkout" || call.authorization != "Bearer "+testBFFSubToken {
		t.Fatalf("checkout upstream call = %+v", call)
	}
	var checkoutBody map[string]string
	if err := json.Unmarshal(call.body, &checkoutBody); err != nil {
		t.Fatalf("decode checkout upstream body: %v", err)
	}
	if len(checkoutBody) != 3 || checkoutBody["owner_account_id"] != testBFFPublicUserID ||
		checkoutBody["owner_email"] != "alice@example.test" || checkoutBody["plan"] != "plus" {
		t.Fatalf("checkout upstream body = %v", checkoutBody)
	}

	routes := []struct {
		path       string
		body       string
		upstream   string
		wantInBody string
	}{
		{"/c/payment/subscription/upgrade", `{"plan":"max"}`, "/internal/subscription/upgrade", `"subscription"`},
		{"/c/payment/subscription/cancel", "", "/internal/subscription/cancel", `"subscription"`},
		{"/c/payment/subscription/resume", "", "/internal/subscription/resume", `"subscription"`},
		{"/c/payment/subscription/portal", "", "/internal/subscription/portal", "https://creem.test/portal/1"},
	}
	for _, tc := range routes {
		rec = doCPRequest(handler, http.MethodPost, tc.path, tc.body, gatewayHumanHeaders())
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.wantInBody) {
			t.Fatalf("%s = %d %s", tc.path, rec.Code, rec.Body.String())
		}
		call = sub.last(t)
		if call.method != http.MethodPost || call.path != tc.upstream || call.authorization != "Bearer "+testBFFSubToken {
			t.Fatalf("%s upstream call = %+v", tc.path, call)
		}
	}
}

func TestCPaymentSubscriptionBFFMissingConfigFailsExplicitly(t *testing.T) {
	// The composed server without a BFF wired must fail visibly rather than 404/OK.
	handler, _ := newTestServer(t, pingOK, pingOK, pingOK)
	rec := doCPRequest(handler, http.MethodGet, "/c/payment/subscription/plans", "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "service_unavailable") {
		t.Fatalf("missing BFF plans = %d %s", rec.Code, rec.Body.String())
	}

	// A BFF with an empty subscription token surfaces explicit 503.
	bff, _, _, _, _ := newBFFTestContext(t)
	bff.Config.SubscriptionToken = ""
	bff.Subscription = subscriptionbff.NewClient(bff.Config.SubscriptionURL, "")
	handler, _ = newCPaymentTestServer(t, bff, nil)
	rec = doCPRequest(handler, http.MethodGet, "/c/payment/subscription/plans", "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "SERVICE_UNAVAILABLE") {
		t.Fatalf("unconfigured BFF plans = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCPaymentWebhookAndTopupRoutes(t *testing.T) {
	subApp := &capturingSubscriptionApp{}
	handler, repo := newCPaymentTestServer(t, nil, subApp)

	// Subscription webhook forwards the exact raw body and signature without auth.
	rawBody := `{ "id": "evt_1", "type": "subscription.paid" }`
	rec := doCPRequest(handler, http.MethodPost, "/c/payment/webhook/subscription/creem", rawBody, map[string]string{
		"creem-signature": "sig_abc123",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ignored":true`) {
		t.Fatalf("subscription webhook = %d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(subApp.raw, []byte(rawBody)) || subApp.signature != "sig_abc123" || subApp.contentType != "application/json" {
		t.Fatalf("subscription webhook forwarding raw=%q signature=%q contentType=%q", subApp.raw, subApp.signature, subApp.contentType)
	}

	// Top-up browser routes keep the legacy body (buyer_identity) semantics.
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/topups", `{"buyer_identity":"hum_1","buyer_email":"b@example.test","amount_usd":"1.05","environment":"uat"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("topup checkout = %d %s", rec.Code, rec.Body.String())
	}
	var checkout struct {
		TopupID   string `json:"topup_id"`
		Provider  string `json:"provider"`
		AmountUSD string `json:"amount_usd"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &checkout); err != nil {
		t.Fatalf("decode checkout: %v", err)
	}
	if checkout.TopupID == "" || checkout.Provider != "creem" || checkout.AmountUSD != "1.05" {
		t.Fatalf("checkout = %+v", checkout)
	}

	rec = doCPRequest(handler, http.MethodGet, "/c/payment/topups/"+checkout.TopupID, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), checkout.TopupID) || !strings.Contains(rec.Body.String(), `"buyerIdentity":"hum_1"`) {
		t.Fatalf("get topup = %d %s", rec.Code, rec.Body.String())
	}
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/topups/"+checkout.TopupID+"/sync", "", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not_alipay_topup") {
		t.Fatalf("sync topup = %d %s", rec.Code, rec.Body.String())
	}

	// A known Alipay top-up reaches the pay page handler; with no Alipay provider
	// configured it fails explicitly with 503 rather than a 404 fallback.
	repo.topups["topup_alipay_1"] = &topupstore.Topup{
		ID: "topup_alipay_1", Kind: topupstore.KindTopup, Provider: "alipay", Status: topupstore.StatusPending,
		BuyerIdentity: "hum_1", AmountUSD: "1.00", CreditAmount: 200, Environment: "uat",
	}
	rec = doCPRequest(handler, http.MethodGet, "/c/payment/alipay/pay/topup_alipay_1", "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Alipay provider unavailable") {
		t.Fatalf("alipay pay page = %d %s", rec.Code, rec.Body.String())
	}

	// Top-up webhooks preserve provider-specific error/response shapes.
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/webhook/topup/waffo", `{}`, nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "provider_not_configured") {
		t.Fatalf("waffo topup webhook = %d %s", rec.Code, rec.Body.String())
	}
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/webhook/topup/creem", `{}`, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid_signature") {
		t.Fatalf("creem topup webhook = %d %s", rec.Code, rec.Body.String())
	}
	rec = doCPRequest(handler, http.MethodPost, "/c/payment/webhook/topup/alipay", "{}", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "fail" {
		t.Fatalf("alipay topup webhook = %d %q", rec.Code, rec.Body.String())
	}

	// Mailpay webhooks are routed to the existing mailpay module handlers.
	for _, path := range []string{"/c/payment/webhook/mailpay/waffo", "/c/payment/webhook/mailpay/creem"} {
		rec = doCPRequest(handler, http.MethodPost, path, "{}", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ignored":true`) {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
}
