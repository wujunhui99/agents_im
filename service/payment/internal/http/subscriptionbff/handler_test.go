package subscriptionbff

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	testHumanInternalID = "usr_human"
	testHumanPublicID   = "hum_human"
	testSubToken        = "test-subscription-token"
	testMailboxToken    = "test-mailbox-token"
)

func humanUser() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:       testHumanInternalID,
		PublicUserId: testHumanPublicID,
		Email:        "alice@example.test",
		DisplayName:  "Alice",
		AccountType:  "user",
	}
}

type recordedCall struct {
	method        string
	path          string
	query         url.Values
	authorization string
	agentID       string
	headers       http.Header
	body          []byte
}

type fakeHTTPServer struct {
	mu      sync.Mutex
	handler http.HandlerFunc
	calls   []recordedCall
}

func (f *fakeHTTPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	call := recordedCall{
		method:        r.Method,
		path:          r.URL.Path,
		query:         r.URL.Query(),
		authorization: r.Header.Get("Authorization"),
		agentID:       r.Header.Get("X-Agent-ID"),
		headers:       r.Header.Clone(),
		body:          raw,
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if f.handler != nil {
		f.handler(w, r)
		return
	}
	writeRaw(w, http.StatusNotFound, `{"error":{"code":"NOT_FOUND","message":"not found"}}`)
}

func (f *fakeHTTPServer) Calls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedCall(nil), f.calls...)
}

func (f *fakeHTTPServer) LastCall(t *testing.T) recordedCall {
	t.Helper()
	calls := f.Calls()
	if len(calls) == 0 {
		t.Fatalf("upstream was not called")
	}
	return calls[len(calls)-1]
}

type fakeUserRPC struct {
	userclient.User
	mu    sync.Mutex
	user  *userpb.UserEntity
	err   error
	calls []*userpb.GetUserByIDRequest
}

func (f *fakeUserRPC) GetUserByID(_ context.Context, in *userpb.GetUserByIDRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.user == nil {
		return &userpb.UserResponse{}, nil
	}
	return &userpb.UserResponse{User: f.user}, nil
}

type fakeAgentOwners struct {
	agentownersv1.AgentOwnersClient
	mu     sync.Mutex
	used   int32
	limit  int32
	agents []*agentownersv1.OwnedAgent
	err    error
	calls  []*agentownersv1.ListOwnedAgentsRequest
}

func (f *fakeAgentOwners) ListOwnedAgents(_ context.Context, in *agentownersv1.ListOwnedAgentsRequest, _ ...grpc.CallOption) (*agentownersv1.ListOwnedAgentsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return &agentownersv1.ListOwnedAgentsResponse{
		Agents:     f.agents,
		QuotaUsed:  f.used,
		QuotaLimit: f.limit,
	}, nil
}

func (f *fakeAgentOwners) Calls() []*agentownersv1.ListOwnedAgentsRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*agentownersv1.ListOwnedAgentsRequest(nil), f.calls...)
}

const activeSubscriptionJSON = `{
	"id": "ssub_abc",
	"owner_account_id": "hum_human",
	"plan": "plus",
	"plan_name": "Plus",
	"status": "active",
	"pending_plan": null,
	"cancel_at_period_end": false,
	"current_period_start": "2026-12-01T00:00:00Z",
	"current_period_end": "2027-01-01T00:00:00Z",
	"entitlements": {"agents": 27, "mailboxes": 27},
	"checkout_url": null,
	"created_at": "2026-12-01T00:00:00Z",
	"updated_at": "2026-12-01T00:00:00Z"
}`

const defaultCatalogJSON = `{
	"currency": "USD",
	"plans": [
		{"code":"starter","name":"Starter","price_usd":"4.99","price_cents":499,"agents":12,"mailboxes":12,"available":true},
		{"code":"plus","name":"Plus","price_usd":"9.99","price_cents":999,"agents":27,"mailboxes":27,"available":true},
		{"code":"pro","name":"Pro","price_usd":"19.99","price_cents":1999,"agents":60,"mailboxes":60,"available":true},
		{"code":"max","name":"Max","price_usd":"59.99","price_cents":5999,"agents":200,"mailboxes":200,"available":true}
	]
}`

const defaultMailboxQuotaJSON = `{
	"owner_account_id": "hum_human",
	"plan": {"seats": 27, "status": "active", "expires_at": "2027-01-01T00:00:00Z"},
	"quota": {
		"base_quantity": 3,
		"purchased_quantity": 0,
		"used_quantity": 4,
		"service_capacity": 30,
		"available_quantity": 26,
		"over_quota": 0
	}
}`

type testEnv struct {
	svc         *ServiceContext
	sub         *fakeHTTPServer
	mailbox     *fakeHTTPServer
	subSrv      *httptest.Server
	mailboxSrv  *httptest.Server
	users       *fakeUserRPC
	agentOwners *fakeAgentOwners
}

func defaultSubHandler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/internal/subscription/catalog":
		writeRaw(w, http.StatusOK, defaultCatalogJSON)
	case "/internal/subscription/subscription":
		writeRaw(w, http.StatusOK, `{"subscription":`+activeSubscriptionJSON+`}`)
	case "/internal/subscription/checkout":
		writeRaw(w, http.StatusCreated, `{"subscription":{"id":"ssub_new","plan":"plus","status":"pending","checkout_url":"https://creem.test/checkout/1"},"checkout_url":"https://creem.test/checkout/1"}`)
	case "/internal/subscription/upgrade", "/internal/subscription/cancel", "/internal/subscription/resume":
		writeRaw(w, http.StatusOK, `{"subscription":`+activeSubscriptionJSON+`}`)
	case "/internal/subscription/portal":
		writeRaw(w, http.StatusOK, `{"url":"https://creem.test/portal/1"}`)
	case "/webhook/creem":
		writeRaw(w, http.StatusOK, `{"received":true}`)
	default:
		writeRaw(w, http.StatusNotFound, `{"error":{"code":"NOT_FOUND","message":"not found"}}`)
	}
}

func defaultMailboxHandler(w http.ResponseWriter, _ *http.Request) {
	writeRaw(w, http.StatusOK, defaultMailboxQuotaJSON)
}

func newTestEnv(t *testing.T, subHandler, mailboxHandler http.HandlerFunc) *testEnv {
	t.Helper()
	sub := &fakeHTTPServer{handler: subHandler}
	mailbox := &fakeHTTPServer{handler: mailboxHandler}
	subSrv := httptest.NewServer(sub)
	mailboxSrv := httptest.NewServer(mailbox)
	t.Cleanup(subSrv.Close)
	t.Cleanup(mailboxSrv.Close)
	users := &fakeUserRPC{user: humanUser()}
	agentOwners := &fakeAgentOwners{used: 2, limit: 30}
	svc := NewServiceContext(Config{
		SubscriptionURL:   subSrv.URL,
		SubscriptionToken: testSubToken,
		MailboxURL:        mailboxSrv.URL,
		MailboxToken:      testMailboxToken,
	}, users, agentOwners)
	return &testEnv{
		svc:         svc,
		sub:         sub,
		mailbox:     mailbox,
		subSrv:      subSrv,
		mailboxSrv:  mailboxSrv,
		users:       users,
		agentOwners: agentOwners,
	}
}

func closedBaseURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	baseURL := srv.URL
	srv.Close()
	return baseURL
}

func writeRaw(w http.ResponseWriter, statusCode int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_, _ = w.Write([]byte(body))
}

func requestWithClaims(
	method string,
	target string,
	body string,
	userID string,
	publicID string,
	accountType string,
) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	ctx := req.Context()
	if userID != "" {
		ctx = context.WithValue(ctx, ctxuser.UserIDClaim, userID)
	}
	if publicID != "" {
		ctx = context.WithValue(ctx, ctxuser.PublicUserIDClaim, publicID)
	}
	if accountType != "" {
		ctx = context.WithValue(ctx, ctxuser.AccountTypeClaim, accountType)
	}
	return req.WithContext(ctx)
}

func humanRequest(method, target, body string) *http.Request {
	return requestWithClaims(method, target, body, testHumanInternalID, testHumanPublicID, ctxuser.AccountTypeHuman)
}

func unauthenticatedRequest(method, target, body string) *http.Request {
	return requestWithClaims(method, target, body, "", "", "")
}

func agentRequest(method, target, body string) *http.Request {
	return requestWithClaims(method, target, body, testHumanInternalID, "agt_token", ctxuser.AccountTypeAgent)
}

func perform(handler http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler(recorder, req)
	return recorder
}

type testEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Field   string          `json:"field"`
}

func decodeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) testEnvelope {
	t.Helper()
	var envelope testEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, recorder.Body.String())
	}
	return envelope
}

func TestPlansHandlerIsPublicAndProxiesCatalog(t *testing.T) {
	env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
	recorder := perform(PlansHandler(env.svc), unauthenticatedRequest(http.MethodGet, "/subscription/plans", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope.Code != "OK" {
		t.Fatalf("code=%q", envelope.Code)
	}
	var catalog struct {
		Currency string `json:"currency"`
		Plans    []struct {
			Code       string `json:"code"`
			PriceUSD   string `json:"price_usd"`
			PriceCents int    `json:"price_cents"`
			Agents     int    `json:"agents"`
			Mailboxes  int    `json:"mailboxes"`
			Available  bool   `json:"available"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(envelope.Data, &catalog); err != nil {
		t.Fatalf("decode catalog data: %v", err)
	}
	if catalog.Currency != "USD" || len(catalog.Plans) != 4 {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}
	if catalog.Plans[0].Code != "starter" || catalog.Plans[0].PriceUSD != "4.99" || catalog.Plans[0].PriceCents != 499 {
		t.Fatalf("starter plan = %+v", catalog.Plans[0])
	}
	if len(env.users.calls) != 0 {
		t.Fatalf("public plans route should not resolve identity on the catalog path")
	}
	call := env.sub.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/subscription/catalog" {
		t.Fatalf("upstream call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testSubToken {
		t.Fatalf("upstream authorization header was not the internal bearer token")
	}
}

func TestSubscriptionHandlerRequiresHumanAuth(t *testing.T) {
	env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
	handler := GetSubscriptionHandler(env.svc)

	recorder := perform(handler, unauthenticatedRequest(http.MethodGet, "/subscription", ""))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = perform(handler, agentRequest(http.MethodGet, "/subscription", ""))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("agent status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if len(env.sub.Calls()) != 0 || len(env.mailbox.Calls()) != 0 {
		t.Fatalf("unauthorized requests must not call internal services")
	}
}

func TestSubscriptionHandlerAggregatesSubscriptionAndUsage(t *testing.T) {
	env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
	recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope.Code != "OK" {
		t.Fatalf("code=%q", envelope.Code)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if _, ok := data["plans"]; ok {
		t.Fatalf("GET /subscription must not include plans: %s", envelope.Data)
	}
	if _, ok := data["subscription"]; !ok {
		t.Fatalf("missing subscription key: %s", envelope.Data)
	}
	var subscription struct {
		ID     string `json:"id"`
		Plan   string `json:"plan"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data["subscription"], &subscription); err != nil {
		t.Fatalf("decode subscription: %v", err)
	}
	if subscription.ID != "ssub_abc" || subscription.Plan != "plus" || subscription.Status != "active" {
		t.Fatalf("subscription = %+v", subscription)
	}

	var usage struct {
		Agents struct {
			Used  int `json:"used"`
			Limit int `json:"limit"`
		} `json:"agents"`
		Mailboxes map[string]json.RawMessage `json:"mailboxes"`
	}
	if err := json.Unmarshal(data["usage"], &usage); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if usage.Agents.Used != 2 || usage.Agents.Limit != 30 {
		t.Fatalf("agent usage = %+v", usage.Agents)
	}
	for _, key := range []string{"used", "service_capacity", "plan_seats", "base_quantity", "purchased_quantity", "available_quantity", "over_quota"} {
		if _, ok := usage.Mailboxes[key]; !ok {
			t.Fatalf("mailbox usage missing %q: %s", key, data["usage"])
		}
	}
	if len(usage.Mailboxes) != 7 {
		t.Fatalf("mailbox usage keys = %v, want exactly the 7 contract keys", usage.Mailboxes)
	}
	var mailboxUsed, serviceCapacity, planSeats int
	_ = json.Unmarshal(usage.Mailboxes["used"], &mailboxUsed)
	_ = json.Unmarshal(usage.Mailboxes["service_capacity"], &serviceCapacity)
	_ = json.Unmarshal(usage.Mailboxes["plan_seats"], &planSeats)
	if mailboxUsed != 4 || serviceCapacity != 30 || planSeats != 27 {
		t.Fatalf("mailbox usage = used:%d capacity:%d plan:%d", mailboxUsed, serviceCapacity, planSeats)
	}

	subCall := env.sub.LastCall(t)
	if subCall.method != http.MethodGet || subCall.path != "/internal/subscription/subscription" {
		t.Fatalf("subscription call = %s %s", subCall.method, subCall.path)
	}
	if subCall.query.Get("owner_account_id") != testHumanPublicID {
		t.Fatalf("owner_account_id query = %q", subCall.query.Get("owner_account_id"))
	}
	if subCall.authorization != "Bearer "+testSubToken {
		t.Fatalf("subscription authorization header mismatch")
	}

	ownerCalls := env.agentOwners.Calls()
	if len(ownerCalls) != 1 || ownerCalls[0].GetOwnerUserId() != testHumanInternalID {
		t.Fatalf("identity ListOwnedAgents calls = %+v", ownerCalls)
	}

	mailboxCall := env.mailbox.LastCall(t)
	if mailboxCall.method != http.MethodGet || mailboxCall.path != "/internal/owner-plan/quota" {
		t.Fatalf("mailbox call = %s %s", mailboxCall.method, mailboxCall.path)
	}
	if mailboxCall.query.Get("owner_account_id") != testHumanPublicID {
		t.Fatalf("mailbox owner_account_id = %q", mailboxCall.query.Get("owner_account_id"))
	}
	if mailboxCall.authorization != "Bearer "+testMailboxToken {
		t.Fatalf("mailbox authorization header mismatch")
	}
	if mailboxCall.agentID != "" {
		t.Fatalf("mailbox owner-plan quota must not send X-Agent-ID")
	}
}

func TestSubscriptionHandlerReturnsNullWhenOwnerHasNoSubscription(t *testing.T) {
	env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/subscription/subscription" {
			writeRaw(w, http.StatusOK, `{"subscription":null}`)
			return
		}
		defaultSubHandler(w, r)
	}, defaultMailboxHandler)
	recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var data struct {
		Subscription json.RawMessage `json:"subscription"`
	}
	if err := json.Unmarshal(decodeEnvelope(t, recorder).Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if string(data.Subscription) != "null" {
		t.Fatalf("subscription = %s, want null", data.Subscription)
	}
}

func TestSubscriptionHandlerFailsExplicitlyWhenUsageDependencyFails(t *testing.T) {
	t.Run("mailbox failure", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, func(w http.ResponseWriter, _ *http.Request) {
			writeRaw(w, http.StatusInternalServerError, `{"error":{"code":"INTERNAL","message":"boom"}}`)
		})
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "boom") {
			t.Fatalf("upstream internals leaked: %s", recorder.Body.String())
		}
	})

	t.Run("identity failure", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		env.agentOwners.err = status.Error(codes.Unavailable, "identity down")
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("invalid mailbox response", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, func(w http.ResponseWriter, _ *http.Request) {
			writeRaw(w, http.StatusOK, `{"owner_account_id":"hum_human"}`)
		})
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("subscription failure", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, _ *http.Request) {
			writeRaw(w, http.StatusBadGateway, `{"error":{"code":"UPSTREAM","message":"provider down"}}`)
		}, defaultMailboxHandler)
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("unconfigured subscription token", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		env.svc.Config.SubscriptionToken = ""
		env.svc.Subscription = NewClient(env.subSrv.URL, "")
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("unreachable subscription service", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		env.svc.Subscription = NewClient(closedBaseURL(t), testSubToken)
		recorder := perform(GetSubscriptionHandler(env.svc), humanRequest(http.MethodGet, "/subscription", ""))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})
}

func TestCreateCheckoutHandler(t *testing.T) {
	t.Run("requires human auth", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), unauthenticatedRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if len(env.sub.Calls()) != 0 {
			t.Fatalf("unauthenticated checkout must not call subscription service")
		}
	})

	t.Run("rejects unknown plan before calling upstream", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"enterprise"}`))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		envelope := decodeEnvelope(t, recorder)
		if envelope.Code != "INVALID_ARGUMENT" {
			t.Fatalf("envelope = %+v", envelope)
		}
		if len(env.sub.Calls()) != 0 {
			t.Fatalf("invalid plan must not call subscription service")
		}
	})

	t.Run("creates checkout with server-derived owner identity", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		envelope := decodeEnvelope(t, recorder)
		if envelope.Code != "OK" {
			t.Fatalf("code=%q", envelope.Code)
		}
		var data struct {
			CheckoutURL  string          `json:"checkout_url"`
			Subscription json.RawMessage `json:"subscription"`
		}
		if err := json.Unmarshal(envelope.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.CheckoutURL != "https://creem.test/checkout/1" || len(data.Subscription) == 0 {
			t.Fatalf("checkout data = %+v", data)
		}
		call := env.sub.LastCall(t)
		if call.method != http.MethodPost || call.path != "/internal/subscription/checkout" {
			t.Fatalf("upstream call = %s %s", call.method, call.path)
		}
		if call.authorization != "Bearer "+testSubToken {
			t.Fatalf("upstream authorization header mismatch")
		}
		var upstreamBody map[string]string
		if err := json.Unmarshal(call.body, &upstreamBody); err != nil {
			t.Fatalf("decode upstream body: %v", err)
		}
		if len(upstreamBody) != 3 {
			t.Fatalf("checkout body keys = %v, want owner_account_id/owner_email/plan", upstreamBody)
		}
		if upstreamBody["owner_account_id"] != testHumanPublicID || upstreamBody["owner_email"] != "alice@example.test" || upstreamBody["plan"] != "plus" {
			t.Fatalf("checkout body = %v", upstreamBody)
		}
	})

	t.Run("maps provider 402 with its code", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/subscription/checkout" {
				writeRaw(w, http.StatusPaymentRequired, `{"error":{"code":"PAYMENT_DECLINED","message":"card declined"}}`)
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusPaymentRequired {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		envelope := decodeEnvelope(t, recorder)
		if envelope.Code != "PAYMENT_DECLINED" || envelope.Message != "card declined" {
			t.Fatalf("envelope = %+v", envelope)
		}
		if string(envelope.Data) != "null" {
			t.Fatalf("data = %s, want null", envelope.Data)
		}
	})

	t.Run("maps 409 conflict with its domain code", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/subscription/checkout" {
				writeRaw(w, http.StatusConflict, `{"error":{"code":"SUBSCRIPTION_ACTIVE","message":"an active subscription already exists"}}`)
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusConflict {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		envelope := decodeEnvelope(t, recorder)
		if envelope.Code != "SUBSCRIPTION_ACTIVE" || envelope.Message != "an active subscription already exists" {
			t.Fatalf("envelope = %+v", envelope)
		}
	})

	t.Run("internal 401 becomes 503 and is not echoed", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/subscription/checkout" {
				writeRaw(w, http.StatusUnauthorized, `{"error":{"code":"UNAUTHENTICATED","message":"bad internal token detail"}}`)
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "bad internal token detail") {
			t.Fatalf("internal auth detail leaked: %s", recorder.Body.String())
		}
	})

	t.Run("invalid upstream success shape is not a fake success", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/subscription/checkout" {
				writeRaw(w, http.StatusCreated, `{"subscription":{"id":"ssub_new"}}`)
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", `{"plan":"plus"}`))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("rejects malformed or unknown fields", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		for _, body := range []string{`{"plan":"plus","price":1}`, `not-json`, `{}`} {
			recorder := perform(CreateCheckoutHandler(env.svc), humanRequest(http.MethodPost, "/subscription/checkout", body))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("body=%q status=%d response=%s", body, recorder.Code, recorder.Body.String())
			}
		}
		if len(env.sub.Calls()) != 0 {
			t.Fatalf("invalid bodies must not call subscription service")
		}
	})
}

func TestUpgradeCancelResumePortalHandlers(t *testing.T) {
	handlers := []struct {
		name   string
		path   string
		build  func(*ServiceContext) http.HandlerFunc
		body   string
		action string
	}{
		{"upgrade", "/subscription/upgrade", UpgradeHandler, `{"plan":"max"}`, "max"},
		{"cancel", "/subscription/cancel", CancelHandler, "", ""},
		{"resume", "/subscription/resume", ResumeHandler, "", ""},
		{"portal", "/subscription/portal", PortalHandler, "", ""},
	}
	for _, tc := range handlers {
		t.Run(tc.name+" requires human auth", func(t *testing.T) {
			env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
			recorder := perform(tc.build(env.svc), unauthenticatedRequest(http.MethodPost, tc.path, tc.body))
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if len(env.sub.Calls()) != 0 {
				t.Fatalf("unauthenticated %s must not call subscription service", tc.name)
			}
		})
		t.Run(tc.name+" proxies human owner", func(t *testing.T) {
			env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
			recorder := perform(tc.build(env.svc), humanRequest(http.MethodPost, tc.path, tc.body))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			envelope := decodeEnvelope(t, recorder)
			if envelope.Code != "OK" {
				t.Fatalf("code=%q", envelope.Code)
			}
			if tc.name == "portal" {
				var portal struct {
					URL string `json:"url"`
				}
				if err := json.Unmarshal(envelope.Data, &portal); err != nil || portal.URL != "https://creem.test/portal/1" {
					t.Fatalf("portal data = %s err=%v", envelope.Data, err)
				}
			} else {
				var result map[string]json.RawMessage
				if err := json.Unmarshal(envelope.Data, &result); err != nil {
					t.Fatalf("decode data: %v", err)
				}
				if _, ok := result["subscription"]; !ok {
					t.Fatalf("%s data missing subscription: %s", tc.name, envelope.Data)
				}
			}
			call := env.sub.LastCall(t)
			if call.method != http.MethodPost || call.path != "/internal/subscription/"+tc.name {
				t.Fatalf("upstream call = %s %s", call.method, call.path)
			}
			if call.authorization != "Bearer "+testSubToken {
				t.Fatalf("upstream authorization header mismatch")
			}
			var upstreamBody map[string]string
			if err := json.Unmarshal(call.body, &upstreamBody); err != nil {
				t.Fatalf("decode upstream body: %v", err)
			}
			if upstreamBody["owner_account_id"] != testHumanPublicID {
				t.Fatalf("upstream body owner = %v", upstreamBody)
			}
			if tc.name == "upgrade" && upstreamBody["plan"] != tc.action {
				t.Fatalf("upstream body plan = %v", upstreamBody)
			}
			if tc.name != "upgrade" && len(upstreamBody) != 1 {
				t.Fatalf("upstream body = %v, want only owner_account_id", upstreamBody)
			}
		})
	}

	t.Run("upgrade 402 maps payment error and does not claim success", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/subscription/upgrade" {
				writeRaw(w, http.StatusPaymentRequired, `{"error":{"code":"PAYMENT_REQUIRED","message":"upgrade payment was declined"}}`)
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		recorder := perform(UpgradeHandler(env.svc), humanRequest(http.MethodPost, "/subscription/upgrade", `{"plan":"max"}`))
		if recorder.Code != http.StatusPaymentRequired {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		envelope := decodeEnvelope(t, recorder)
		if envelope.Code != "PAYMENT_REQUIRED" || envelope.Message != "upgrade payment was declined" {
			t.Fatalf("envelope = %+v", envelope)
		}
	})
}

func TestWebhookCreemForwardsRawBodyAndSignature(t *testing.T) {
	t.Run("forwards raw bytes without auth and preserves upstream status/body", func(t *testing.T) {
		rawBody := []byte(`{ "id": "evt_1", "type": "subscription.paid" }`)
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/webhook/creem" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"queued":true}`))
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)

		req := httptest.NewRequest(http.MethodPost, "/subscription/webhook/creem", bytes.NewReader(rawBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("creem-signature", "sig_abc123")
		recorder := perform(WebhookCreemHandler(env.svc), req)
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if recorder.Body.String() != `{"queued":true}` {
			t.Fatalf("body was wrapped or altered: %s", recorder.Body.String())
		}
		seen := env.sub.LastCall(t)
		if seen.method != http.MethodPost || seen.path != "/webhook/creem" {
			t.Fatalf("upstream call = %s %s", seen.method, seen.path)
		}
		if !bytes.Equal(seen.body, rawBody) {
			t.Fatalf("raw body was altered: got %q want %q", seen.body, rawBody)
		}
		if seen.headers.Get("Creem-Signature") != "sig_abc123" {
			t.Fatalf("creem-signature header = %q", seen.headers.Get("Creem-Signature"))
		}
		if seen.authorization != "" {
			t.Fatalf("webhook upstream call must not carry Authorization, got %q", seen.authorization)
		}
	})

	t.Run("preserves upstream error status and body", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/webhook/creem" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"INVALID_SIGNATURE","message":"signature mismatch"}}`))
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)

		req := httptest.NewRequest(http.MethodPost, "/subscription/webhook/creem", strings.NewReader(`{"id":"evt_bad"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("creem-signature", "sig_bad")
		recorder := perform(WebhookCreemHandler(env.svc), req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if recorder.Body.String() != `{"error":{"code":"INVALID_SIGNATURE","message":"signature mismatch"}}` {
			t.Fatalf("upstream error body changed: %s", recorder.Body.String())
		}
	})

	t.Run("forwards missing signature for upstream to reject", func(t *testing.T) {
		env := newTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/webhook/creem" {
				if r.Header.Get("creem-signature") != "" {
					t.Errorf("unexpected signature header %q", r.Header.Get("creem-signature"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"missing signature"}}`))
				return
			}
			defaultSubHandler(w, r)
		}, defaultMailboxHandler)
		req := httptest.NewRequest(http.MethodPost, "/subscription/webhook/creem", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		recorder := perform(WebhookCreemHandler(env.svc), req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("rejects oversized body without calling upstream", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		body := strings.Repeat("a", maxWebhookBodyBytes+1)
		req := httptest.NewRequest(http.MethodPost, "/subscription/webhook/creem", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		recorder := perform(WebhookCreemHandler(env.svc), req)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if len(env.sub.Calls()) != 0 {
			t.Fatalf("oversized webhook body must not be forwarded")
		}
	})

	t.Run("unreachable subscription service fails explicitly", func(t *testing.T) {
		env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
		env.svc.Subscription = NewClient(closedBaseURL(t), testSubToken)
		req := httptest.NewRequest(http.MethodPost, "/subscription/webhook/creem", strings.NewReader(`{"id":"evt_1"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("creem-signature", "sig")
		recorder := perform(WebhookCreemHandler(env.svc), req)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})
}

func TestConfigFromEnvReadsSubscriptionAndMailboxSettings(t *testing.T) {
	t.Setenv("SUBSCRIPTION_URL", " http://subscription.test:8792 ")
	t.Setenv("SUBSCRIPTION_INTERNAL_TOKEN", " sub-token ")
	t.Setenv("MAILBOX_URL", " http://mailbox.test:8091 ")
	t.Setenv("MAILBOX_INTERNAL_TOKEN", " mb-token ")
	t.Setenv("IDENTITY_RPC_ENDPOINT", " identity-rpc.test:9090 ")
	cfg := ConfigFromEnv()
	if cfg.SubscriptionURL != "http://subscription.test:8792" ||
		cfg.SubscriptionToken != "sub-token" ||
		cfg.MailboxURL != "http://mailbox.test:8091" ||
		cfg.MailboxToken != "mb-token" ||
		cfg.IdentityRPCEndpoint != "identity-rpc.test:9090" {
		t.Fatalf("ConfigFromEnv() = %+v", cfg)
	}
	t.Setenv("SUBSCRIPTION_URL", "")
	t.Setenv("PAYMENT_HTTP_PORT", "")
	t.Setenv("PORT", "")
	client := NewClient("", "tok")
	if client.upstream.baseURL != "http://127.0.0.1:8788" {
		t.Fatalf("default subscription base URL = %q", client.upstream.baseURL)
	}
	mailbox := NewMailboxQuotaClient("", "tok")
	if mailbox.upstream.baseURL != DefaultMailboxURL {
		t.Fatalf("default mailbox base URL = %q", mailbox.upstream.baseURL)
	}
}

func TestDefaultSubscriptionURLTracksPaymentHTTPPort(t *testing.T) {
	t.Setenv("PAYMENT_HTTP_PORT", "")
	t.Setenv("PORT", "")
	if got := DefaultSubscriptionURL(); got != "http://127.0.0.1:8788" {
		t.Fatalf("default subscription URL = %q", got)
	}
	t.Setenv("PAYMENT_HTTP_PORT", "18788")
	if got := DefaultSubscriptionURL(); got != "http://127.0.0.1:18788" {
		t.Fatalf("PAYMENT_HTTP_PORT subscription URL = %q", got)
	}
	t.Setenv("PAYMENT_HTTP_PORT", "")
	t.Setenv("PORT", "19000")
	if got := DefaultSubscriptionURL(); got != "http://127.0.0.1:19000" {
		t.Fatalf("PORT subscription URL = %q", got)
	}
	if got := LoopbackURL(0); got != "http://127.0.0.1:8788" {
		t.Fatalf("LoopbackURL(0) = %q", got)
	}
	if got := LoopbackURL(19999); got != "http://127.0.0.1:19999" {
		t.Fatalf("LoopbackURL(19999) = %q", got)
	}
}

func TestConfigForHTTPPortDefaultsSubscriptionToSelf(t *testing.T) {
	t.Setenv("SUBSCRIPTION_URL", "")
	t.Setenv("MAILBOX_URL", "")
	t.Setenv("IDENTITY_RPC_ENDPOINT", "")
	t.Setenv("AUTH_RPC_ENDPOINT", "auth-rpc.test:9090")
	cfg := ConfigForHTTPPort(18888)
	if cfg.SubscriptionURL != "http://127.0.0.1:18888" {
		t.Fatalf("SubscriptionURL = %q", cfg.SubscriptionURL)
	}
	if cfg.MailboxURL != DefaultMailboxURL {
		t.Fatalf("MailboxURL = %q", cfg.MailboxURL)
	}
	if cfg.IdentityRPCEndpoint != "auth-rpc.test:9090" {
		t.Fatalf("IdentityRPCEndpoint = %q", cfg.IdentityRPCEndpoint)
	}
	t.Setenv("AUTH_RPC_ENDPOINT", "")
	if got := ConfigFromEnv().IdentityRPCEndpoint; got != DefaultIdentityRPCEndpoint {
		t.Fatalf("default identity endpoint = %q", got)
	}
}

func TestNewIdentityClientsValidatesEndpoint(t *testing.T) {
	if _, err := NewIdentityClients(" "); err == nil {
		t.Fatal("empty identity endpoint must fail")
	}
	if _, err := NewIdentityClients("not-a-host-port"); err == nil {
		t.Fatal("malformed identity endpoint must fail")
	}
	clients, err := NewIdentityClients("127.0.0.1:19090")
	if err != nil {
		t.Fatalf("NewIdentityClients: %v", err)
	}
	if clients.Users == nil || clients.AgentOwners == nil {
		t.Fatal("identity clients must be constructed")
	}
	if err := clients.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestMissingSubscriptionTokenFailsPlansExplicitly(t *testing.T) {
	env := newTestEnv(t, defaultSubHandler, defaultMailboxHandler)
	env.svc.Subscription = NewClient(env.subSrv.URL, "")
	recorder := perform(PlansHandler(env.svc), unauthenticatedRequest(http.MethodGet, "/subscription/plans", ""))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if decodeEnvelope(t, recorder).Code != "SERVICE_UNAVAILABLE" {
		t.Fatalf("body = %s", recorder.Body.String())
	}
	if len(env.sub.Calls()) != 0 {
		t.Fatalf("unconfigured plans route must not call subscription service")
	}
}
