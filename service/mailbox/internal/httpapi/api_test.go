package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const (
	testInternalToken = "test-internal-token"
	testInboundSecret = "test-inbound-secret"
	testGrantToken    = "test-grant-token"
	testAgentID       = "agt_test_agent"
)

var (
	testHTTPNow   = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	testMailboxID = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	testGrantID   = uuid.MustParse("22222222-2222-4222-8222-222222222222")
)

type stubApp struct {
	claimFn            func(ctx context.Context, agentID, prefix, domain string) (service.ClaimResult, error)
	getMailboxFn       func(ctx context.Context, agentID string) (service.ClaimResult, error)
	listMailboxesFn    func(ctx context.Context, agentID string) (service.MailboxList, error)
	getQuotaFn         func(ctx context.Context, agentID string) (service.Quota, error)
	domainsResult      service.MailboxDomains
	listInboxFn        func(ctx context.Context, agentID string, query service.InboxQuery) (service.InboxPage, error)
	getMessageFn       func(ctx context.Context, agentID, rawID, rawMailboxID string) (service.Message, error)
	listOrgMailboxesFn func(ctx context.Context, rawOrgID string) ([]service.Mailbox, error)
	listOrgInboxFn     func(ctx context.Context, rawOrgID, rawMailboxID string, query service.InboxQuery) (service.InboxPage, error)
	getOrgMessageFn    func(ctx context.Context, rawOrgID, rawMailboxID, rawMessageID string) (service.Message, error)
	assignOrgFn        func(ctx context.Context, agentID, rawMailboxID, rawOrgID string) (service.Mailbox, error)
	removeOrgFn        func(ctx context.Context, agentID, rawMailboxID string) (service.Mailbox, error)
	createGrantFn      func(ctx context.Context, req service.GrantRequest) (service.GrantResult, error)
	upsertOwnerPlanFn  func(ctx context.Context, req service.OwnerPlanRequest) (service.OwnerPlanResult, error)
	ownerPlanQuotaFn   func(ctx context.Context, rawOwnerAccountID string) (service.OwnerPlanQuota, error)
	inboundFn          func(ctx context.Context, raw []byte) (service.InboundResult, error)

	claimCalls            int
	getMailboxCalls       int
	listMailboxesCalls    int
	getQuotaCalls         int
	domainsCalls          int
	listInboxCalls        int
	getMessageCalls       int
	listOrgMailboxesCalls int
	listOrgInboxCalls     int
	getOrgMessageCalls    int
	assignOrgCalls        int
	removeOrgCalls        int
	createGrantCalls      int
	upsertOwnerPlanCalls  int
	ownerPlanQuotaCalls   int
	inboundCalls          int

	lastAgentID      string
	lastPrefix       string
	lastDomain       string
	lastQuery        service.InboxQuery
	lastMessageID    string
	lastMailboxID    string
	lastOrgID        string
	lastOrgMailboxID string
	lastOrgMessageID string
	lastGrant        service.GrantRequest
	lastOwnerPlanReq service.OwnerPlanRequest
	lastOwnerQuotaID string
	lastInboundRaw   []byte
}

func (s *stubApp) Claim(ctx context.Context, agentID, prefix, domain string) (service.ClaimResult, error) {
	s.claimCalls++
	s.lastAgentID = agentID
	s.lastPrefix = prefix
	s.lastDomain = domain
	if s.claimFn != nil {
		return s.claimFn(ctx, agentID, prefix, domain)
	}
	return service.ClaimResult{}, nil
}

func (s *stubApp) GetMailbox(ctx context.Context, agentID string) (service.ClaimResult, error) {
	s.getMailboxCalls++
	s.lastAgentID = agentID
	if s.getMailboxFn != nil {
		return s.getMailboxFn(ctx, agentID)
	}
	return service.ClaimResult{}, nil
}

func (s *stubApp) ListMailboxes(ctx context.Context, agentID string) (service.MailboxList, error) {
	s.listMailboxesCalls++
	s.lastAgentID = agentID
	if s.listMailboxesFn != nil {
		return s.listMailboxesFn(ctx, agentID)
	}
	return service.MailboxList{}, nil
}

func (s *stubApp) GetQuota(ctx context.Context, agentID string) (service.Quota, error) {
	s.getQuotaCalls++
	s.lastAgentID = agentID
	if s.getQuotaFn != nil {
		return s.getQuotaFn(ctx, agentID)
	}
	return service.Quota{}, nil
}

func (s *stubApp) Domains() service.MailboxDomains {
	s.domainsCalls++
	return s.domainsResult
}

func TestInternalDomainsEndpoint(t *testing.T) {
	app := &stubApp{domainsResult: service.MailboxDomains{
		Domains:       []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz", "agtsi.xyz"},
		DefaultDomain: "agtim.io",
	}}
	handler := newTestAPI(app, nil, nil).Handler()

	unauth := perform(handler, httptest.NewRequest(http.MethodGet, "/internal/domains", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /internal/domains = %d", unauth.Code)
	}
	if app.domainsCalls != 0 {
		t.Fatalf("unauthenticated request reached the application %d time(s)", app.domainsCalls)
	}

	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/domains", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /internal/domains = %d %s", recorder.Code, recorder.Body.String())
	}
	var body service.MailboxDomains
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode domains response: %v", err)
	}
	if len(body.Domains) != 4 || body.Domains[0] != "agtim.io" || body.Domains[1] != "agenticim.xyz" ||
		body.Domains[2] != "agtrsi.xyz" || body.Domains[3] != "agtsi.xyz" || body.DefaultDomain != "agtim.io" {
		t.Fatalf("domains response = %#v", body)
	}
	if app.domainsCalls != 1 {
		t.Fatalf("Domains call = %d", app.domainsCalls)
	}
}

func (s *stubApp) ListInbox(ctx context.Context, agentID string, query service.InboxQuery) (service.InboxPage, error) {
	s.listInboxCalls++
	s.lastAgentID = agentID
	s.lastQuery = query
	if s.listInboxFn != nil {
		return s.listInboxFn(ctx, agentID, query)
	}
	return service.InboxPage{}, nil
}

func (s *stubApp) GetMessage(ctx context.Context, agentID, rawID, rawMailboxID string) (service.Message, error) {
	s.getMessageCalls++
	s.lastAgentID = agentID
	s.lastMessageID = rawID
	s.lastMailboxID = rawMailboxID
	if s.getMessageFn != nil {
		return s.getMessageFn(ctx, agentID, rawID, rawMailboxID)
	}
	return service.Message{}, nil
}

func (s *stubApp) ListOrganizationMailboxes(ctx context.Context, rawOrgID string) ([]service.Mailbox, error) {
	s.listOrgMailboxesCalls++
	s.lastOrgID = rawOrgID
	if s.listOrgMailboxesFn != nil {
		return s.listOrgMailboxesFn(ctx, rawOrgID)
	}
	return []service.Mailbox{}, nil
}

func (s *stubApp) ListOrganizationInbox(ctx context.Context, rawOrgID, rawMailboxID string, query service.InboxQuery) (service.InboxPage, error) {
	s.listOrgInboxCalls++
	s.lastOrgID, s.lastOrgMailboxID, s.lastQuery = rawOrgID, rawMailboxID, query
	if s.listOrgInboxFn != nil {
		return s.listOrgInboxFn(ctx, rawOrgID, rawMailboxID, query)
	}
	return service.InboxPage{}, nil
}

func (s *stubApp) GetOrganizationMessage(ctx context.Context, rawOrgID, rawMailboxID, rawMessageID string) (service.Message, error) {
	s.getOrgMessageCalls++
	s.lastOrgID, s.lastOrgMailboxID, s.lastOrgMessageID = rawOrgID, rawMailboxID, rawMessageID
	if s.getOrgMessageFn != nil {
		return s.getOrgMessageFn(ctx, rawOrgID, rawMailboxID, rawMessageID)
	}
	return service.Message{}, nil
}

func (s *stubApp) AssignMailboxOrganization(ctx context.Context, agentID, rawMailboxID, rawOrgID string) (service.Mailbox, error) {
	s.assignOrgCalls++
	s.lastAgentID, s.lastMailboxID, s.lastOrgID = agentID, rawMailboxID, rawOrgID
	if s.assignOrgFn != nil {
		return s.assignOrgFn(ctx, agentID, rawMailboxID, rawOrgID)
	}
	return service.Mailbox{}, nil
}

func (s *stubApp) RemoveMailboxOrganization(ctx context.Context, agentID, rawMailboxID string) (service.Mailbox, error) {
	s.removeOrgCalls++
	s.lastAgentID, s.lastMailboxID = agentID, rawMailboxID
	if s.removeOrgFn != nil {
		return s.removeOrgFn(ctx, agentID, rawMailboxID)
	}
	return service.Mailbox{}, nil
}

func (s *stubApp) CreateGrant(ctx context.Context, req service.GrantRequest) (service.GrantResult, error) {
	s.createGrantCalls++
	s.lastGrant = req
	if s.createGrantFn != nil {
		return s.createGrantFn(ctx, req)
	}
	return service.GrantResult{}, nil
}

func (s *stubApp) UpsertOwnerPlan(ctx context.Context, req service.OwnerPlanRequest) (service.OwnerPlanResult, error) {
	s.upsertOwnerPlanCalls++
	s.lastOwnerPlanReq = req
	if s.upsertOwnerPlanFn != nil {
		return s.upsertOwnerPlanFn(ctx, req)
	}
	return service.OwnerPlanResult{}, nil
}

func (s *stubApp) GetOwnerPlanQuota(ctx context.Context, rawOwnerAccountID string) (service.OwnerPlanQuota, error) {
	s.ownerPlanQuotaCalls++
	s.lastOwnerQuotaID = rawOwnerAccountID
	if s.ownerPlanQuotaFn != nil {
		return s.ownerPlanQuotaFn(ctx, rawOwnerAccountID)
	}
	return service.OwnerPlanQuota{}, nil
}

func (s *stubApp) Inbound(ctx context.Context, raw []byte) (service.InboundResult, error) {
	s.inboundCalls++
	s.lastInboundRaw = append([]byte(nil), raw...)
	if s.inboundFn != nil {
		return s.inboundFn(ctx, raw)
	}
	return service.InboundResult{}, nil
}

func newTestAPI(app Application, ping func(context.Context) error, mutate func(*Options)) *API {
	opts := Options{
		InternalToken: testInternalToken,
		InboundSecret: testInboundSecret,
		GrantToken:    testGrantToken,
		MaxRawBytes:   1 << 20,
		Now:           func() time.Time { return testHTTPNow },
		Logger:        log.New(io.Discard, "", 0),
	}
	if mutate != nil {
		mutate(&opts)
	}
	return New(app, ping, opts)
}

func authedRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	req.Header.Set("X-Mail-Owner-ID", testAgentID)
	return req
}

func grantRequest(body io.Reader) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/internal/grants", body)
	req.Header.Set("Authorization", "Bearer "+testGrantToken)
	return req
}

func perform(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

type testErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	} `json:"error"`
}

func decodeErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) testErrorEnvelope {
	t.Helper()
	var envelope testErrorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v (body=%s)", err, recorder.Body.String())
	}
	return envelope
}

func TestHealthEndpointsDoNotRequireAuth(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, func(context.Context) error { return nil }, nil).Handler()

	health := perform(handler, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"status":"ok"`) {
		t.Fatalf("healthz = %d %s", health.Code, health.Body.String())
	}
	ready := perform(handler, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusOK || !strings.Contains(ready.Body.String(), `"status":"ready"`) {
		t.Fatalf("readyz = %d %s", ready.Code, ready.Body.String())
	}

	downHandler := newTestAPI(app, func(context.Context) error { return errors.New("postgres down") }, nil).Handler()
	notReady := perform(downHandler, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if notReady.Code != http.StatusServiceUnavailable || !strings.Contains(notReady.Body.String(), `"status":"not_ready"`) {
		t.Fatalf("readyz down = %d %s", notReady.Code, notReady.Body.String())
	}
	if stillAlive := perform(downHandler, httptest.NewRequest(http.MethodGet, "/healthz", nil)); stillAlive.Code != http.StatusOK {
		t.Fatalf("healthz while DB down = %d", stillAlive.Code)
	}
}

func TestInternalRoutesRequireBearerAndAgent(t *testing.T) {
	app := &stubApp{
		getMailboxFn: func(context.Context, string) (service.ClaimResult, error) {
			return service.ClaimResult{Mailbox: service.Mailbox{
				ID:        testMailboxID,
				Address:   "clink-test@agtim.xyz",
				Prefix:    "clink-test",
				Domain:    "agtim.xyz",
				IsPrimary: true,
				Status:    service.MailboxStatusActive,
				CreatedAt: testHTTPNow,
			}}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()

	cases := []struct {
		name  string
		auth  string
		agent string
	}{
		{name: "missing authorization", agent: testAgentID},
		{name: "wrong token", auth: "Bearer wrong-token", agent: testAgentID},
		{name: "wrong scheme", auth: "Basic " + testInternalToken, agent: testAgentID},
		{name: "grant token is not an internal token", auth: "Bearer " + testGrantToken, agent: testAgentID},
		{name: "missing agent", auth: "Bearer " + testInternalToken},
		{name: "malformed agent", auth: "Bearer " + testInternalToken, agent: "bad owner!"},
		{name: "invalid agent characters", auth: "Bearer " + testInternalToken, agent: "agt_bad agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/internal/mailbox", nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.agent != "" {
				req.Header.Set("X-Mail-Owner-ID", tc.agent)
			}
			recorder := perform(handler, req)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", recorder.Code)
			}
			envelope := decodeErrorEnvelope(t, recorder)
			if envelope.Error.Code != string(service.CodeUnauthenticated) {
				t.Fatalf("code = %q", envelope.Error.Code)
			}
		})
	}
	if app.getMailboxCalls != 0 {
		t.Fatalf("unauthenticated requests reached the application %d time(s)", app.getMailboxCalls)
	}

	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/mailbox", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("authed GET /internal/mailbox = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.getMailboxCalls != 1 || app.lastAgentID != testAgentID {
		t.Fatalf("application call = %d agent=%q", app.getMailboxCalls, app.lastAgentID)
	}
}

func TestGrantRouteAcceptsOnlyGrantToken(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()
	body := `{"agent_id":"agt_test_agent","quantity":1}`

	unauth := perform(handler, httptest.NewRequest(http.MethodPost, "/internal/grants", strings.NewReader(body)))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated grant status = %d, want 401", unauth.Code)
	}
	// Internal token plus a valid X-Mail-Owner-ID must not authorize the grant route.
	internal := perform(handler, authedRequest(http.MethodPost, "/internal/grants", strings.NewReader(body)))
	if internal.Code != http.StatusUnauthorized {
		t.Fatalf("internal-token grant status = %d, want 401", internal.Code)
	}
	// X-Mail-Owner-ID is never trusted as authorization.
	agentOnly := httptest.NewRequest(http.MethodPost, "/internal/grants", strings.NewReader(body))
	agentOnly.Header.Set("X-Mail-Owner-ID", testAgentID)
	if recorder := perform(handler, agentOnly); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("X-Mail-Owner-ID-only grant status = %d, want 401", recorder.Code)
	}
	wrong := httptest.NewRequest(http.MethodPost, "/internal/grants", strings.NewReader(body))
	wrong.Header.Set("Authorization", "Bearer wrong-grant-token")
	if recorder := perform(handler, wrong); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong grant token status = %d, want 401", recorder.Code)
	}
	if app.createGrantCalls != 0 {
		t.Fatalf("unauthorized grant reached the application %d time(s)", app.createGrantCalls)
	}

	authorized := perform(handler, grantRequest(strings.NewReader(body)))
	if authorized.Code != http.StatusOK {
		t.Fatalf("grant with grant token = %d %s", authorized.Code, authorized.Body.String())
	}
	if app.createGrantCalls != 1 || app.lastGrant.AgentID != "agt_test_agent" {
		t.Fatalf("grant call = %d request=%#v", app.createGrantCalls, app.lastGrant)
	}
	// A malformed X-Mail-Owner-ID header is ignored on the grant route; the body
	// agent_id is authoritative.
	withBadHeader := grantRequest(strings.NewReader(body))
	withBadHeader.Header.Set("X-Mail-Owner-ID", "not-an-agent")
	if recorder := perform(handler, withBadHeader); recorder.Code != http.StatusOK {
		t.Fatalf("grant with junk X-Mail-Owner-ID = %d %s", recorder.Code, recorder.Body.String())
	}

	// Grant token must not authorize the normal agent-scoped routes.
	grantAsInternal := httptest.NewRequest(http.MethodGet, "/internal/mailbox", nil)
	grantAsInternal.Header.Set("Authorization", "Bearer "+testGrantToken)
	grantAsInternal.Header.Set("X-Mail-Owner-ID", testAgentID)
	if recorder := perform(handler, grantAsInternal); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("grant token on /internal/mailbox = %d, want 401", recorder.Code)
	}

	// An API without a configured grant token fails closed.
	unconfigured := newTestAPI(app, nil, func(opts *Options) { opts.GrantToken = "" }).Handler()
	if recorder := perform(unconfigured, grantRequest(strings.NewReader(body))); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("grant without configured token = %d, want 401", recorder.Code)
	}
}

func TestCreateGrantResponseAndRequestMapping(t *testing.T) {
	app := &stubApp{
		createGrantFn: func(_ context.Context, req service.GrantRequest) (service.GrantResult, error) {
			return service.GrantResult{
				Grant: service.QuotaGrant{
					GrantID:        testGrantID,
					OwnerAccountID: req.AgentID,
					Quantity:       req.Quantity,
					Source:         req.Source,
					OrderID:        req.OrderID,
					OrderLineID:    req.OrderLineID,
					BuyerAccountID: req.BuyerAccountID,
					StartsAt:       testHTTPNow.Add(-time.Hour),
					ExpiresAt:      testHTTPNow.Add(24 * time.Hour),
					Status:         service.GrantStatusActive,
					IdempotencyKey: req.IdempotencyKey,
					CreatedAt:      testHTTPNow,
				},
				Quota: service.Quota{
					BaseQuantity: 3, PurchasedQuantity: 20, UsedQuantity: 1, AvailableQuantity: 22,
					ClaimCapacity: 23, ServiceCapacity: 23, OverQuota: 0,
					Grants: []service.QuotaGrantView{{
						GrantID: testGrantID, Quantity: 20,
						StartsAt: testHTTPNow.Add(-time.Hour), ExpiresAt: testHTTPNow.Add(24 * time.Hour),
						Status: service.GrantStatusActive,
					}},
				},
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	body := `{"agent_id":"agt_test_agent","quantity":20,"source":"mailpay","order_id":"mord_1","order_line_id":"line_1","buyer_account_id":"hum_buyer","starts_at":"2026-01-02T02:04:05Z","expires_at":"2026-12-31T00:00:00Z","idempotency_key":"waffo:evt_1"}`
	recorder := perform(handler, grantRequest(strings.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("grant status = %d %s", recorder.Code, recorder.Body.String())
	}
	wantRequest := service.GrantRequest{
		AgentID: "agt_test_agent", Quantity: 20, Source: "mailpay", OrderID: "mord_1",
		OrderLineID: "line_1", BuyerAccountID: "hum_buyer",
		StartsAt: "2026-01-02T02:04:05Z", ExpiresAt: "2026-12-31T00:00:00Z",
		IdempotencyKey: "waffo:evt_1",
	}
	if app.lastGrant != wantRequest {
		t.Fatalf("grant request passed to service = %#v, want %#v", app.lastGrant, wantRequest)
	}
	var response struct {
		Grant struct {
			GrantID        string `json:"grant_id"`
			OwnerAccountID string `json:"owner_account_id"`
			Quantity       int    `json:"quantity"`
			Source         string `json:"source"`
			OrderID        string `json:"order_id"`
			OrderLineID    string `json:"order_line_id"`
			BuyerAccountID string `json:"buyer_account_id"`
			StartsAt       string `json:"starts_at"`
			ExpiresAt      string `json:"expires_at"`
			Status         string `json:"status"`
			IdempotencyKey string `json:"idempotency_key"`
			CreatedAt      string `json:"created_at"`
		} `json:"grant"`
		Quota struct {
			BaseQuantity      int `json:"base_quantity"`
			PurchasedQuantity int `json:"purchased_quantity"`
			UsedQuantity      int `json:"used_quantity"`
			AvailableQuantity int `json:"available_quantity"`
			ClaimCapacity     int `json:"claim_capacity"`
			ServiceCapacity   int `json:"service_capacity"`
			OverQuota         int `json:"over_quota"`
			Grants            []struct {
				GrantID   string `json:"grant_id"`
				Quantity  int    `json:"quantity"`
				StartsAt  string `json:"starts_at"`
				ExpiresAt string `json:"expires_at"`
				Status    string `json:"status"`
			} `json:"grants"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode grant response: %v", err)
	}
	if response.Grant.GrantID != testGrantID.String() || response.Grant.OwnerAccountID != "agt_test_agent" ||
		response.Grant.Quantity != 20 || response.Grant.Source != "mailpay" || response.Grant.OrderID != "mord_1" ||
		response.Grant.OrderLineID != "line_1" || response.Grant.BuyerAccountID != "hum_buyer" ||
		response.Grant.Status != "active" || response.Grant.IdempotencyKey != "waffo:evt_1" ||
		response.Grant.StartsAt != "2026-01-02T02:04:05.123456789Z" || response.Grant.CreatedAt != "2026-01-02T03:04:05.123456789Z" {
		t.Fatalf("grant response = %#v", response.Grant)
	}
	q := response.Quota
	if q.BaseQuantity != 3 || q.PurchasedQuantity != 20 || q.UsedQuantity != 1 || q.AvailableQuantity != 22 ||
		q.ClaimCapacity != 23 || q.ServiceCapacity != 23 || q.OverQuota != 0 || len(q.Grants) != 1 ||
		q.Grants[0].GrantID != testGrantID.String() || q.Grants[0].Quantity != 20 || q.Grants[0].Status != "active" {
		t.Fatalf("quota response = %#v", q)
	}

	for _, body := range []string{"", "{", `{"agent_id":123}`, `{"agent_id":"agt_test_agent"} trailing`} {
		recorder := perform(handler, grantRequest(strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("grant body %q status = %d, want 400", body, recorder.Code)
			continue
		}
		if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != "INVALID_ARGUMENT" {
			t.Errorf("grant body %q code = %q", body, envelope.Error.Code)
		}
	}
	if app.createGrantCalls != 1 {
		t.Fatalf("invalid grant JSON reached the application (%d calls)", app.createGrantCalls)
	}
}

func TestSendIsNotImplementedAfterAuth(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	unauth := perform(handler, httptest.NewRequest(http.MethodPost, "/internal/messages/send", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated send status = %d, want 401", unauth.Code)
	}
	recorder := perform(handler, authedRequest(http.MethodPost, "/internal/messages/send", nil))
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("send status = %d, want 501", recorder.Code)
	}
	envelope := decodeErrorEnvelope(t, recorder)
	if envelope.Error.Code != unsupportedSendCode {
		t.Fatalf("send code = %q, want %q", envelope.Error.Code, unsupportedSendCode)
	}
	if app.claimCalls+app.inboundCalls != 0 {
		t.Fatal("send reached an application write path")
	}
}

func TestUnknownInternalRouteAuthenticatesThen404(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	unauth := perform(handler, httptest.NewRequest(http.MethodGet, "/internal/unknown", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unknown internal route without auth = %d, want 401", unauth.Code)
	}
	authed := perform(handler, authedRequest(http.MethodGet, "/internal/unknown", nil))
	if authed.Code != http.StatusNotFound {
		t.Fatalf("unknown internal route with auth = %d, want 404", authed.Code)
	}
	if envelope := decodeErrorEnvelope(t, authed); envelope.Error.Code != string(service.CodeNotFound) {
		t.Fatalf("unknown route code = %q", envelope.Error.Code)
	}
}

func TestGetMailboxErrorEnvelope(t *testing.T) {
	app := &stubApp{
		getMailboxFn: func(context.Context, string) (service.ClaimResult, error) {
			return service.ClaimResult{}, &service.Error{Code: service.CodeNotFound, Message: "mailbox not claimed"}
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/mailbox", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q", contentType)
	}
	envelope := decodeErrorEnvelope(t, recorder)
	if envelope.Error.Code != "NOT_FOUND" || envelope.Error.Message != "mailbox not claimed" || envelope.Error.Field != "" {
		t.Fatalf("envelope = %#v", envelope)
	}
	var raw map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw response: %v", err)
	}
	errorBody, ok := raw["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error object: %v", raw)
	}
	if _, present := errorBody["field"]; present {
		t.Fatalf("empty field must be omitted: %v", errorBody)
	}
}

func TestGetMailboxInternalErrorDoesNotLeak(t *testing.T) {
	app := &stubApp{
		getMailboxFn: func(context.Context, string) (service.ClaimResult, error) {
			return service.ClaimResult{}, errors.New("secret-internal-detail from storage")
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/mailbox", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "secret-internal-detail") {
		t.Fatalf("internal error details leaked: %s", recorder.Body.String())
	}
	envelope := decodeErrorEnvelope(t, recorder)
	if envelope.Error.Code != "INTERNAL" || envelope.Error.Message != "internal error" {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestClaimSuccessRequestValidationAndResponse(t *testing.T) {
	app := &stubApp{
		claimFn: func(_ context.Context, agentID, prefix, domain string) (service.ClaimResult, error) {
			return service.ClaimResult{
				Mailbox: service.Mailbox{
					ID:             testMailboxID,
					OwnerAccountID: agentID,
					Address:        prefix + "@agtim.io",
					Prefix:         prefix,
					Domain:         "agtim.io",
					IsPrimary:      true,
					Status:         service.MailboxStatusActive,
					CreatedAt:      testHTTPNow,
				},
				Quota: service.Quota{
					BaseQuantity: 3, PurchasedQuantity: 0, UsedQuantity: 1, AvailableQuantity: 2,
					ClaimCapacity: 3, ServiceCapacity: 3, OverQuota: 0,
					Grants: []service.QuotaGrantView{},
				},
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()

	recorder := perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(`{"prefix":"clink-test","domain":"agtim.io"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("claim status = %d %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Mailbox struct {
			ID        string `json:"id"`
			Address   string `json:"address"`
			Prefix    string `json:"prefix"`
			Domain    string `json:"domain"`
			IsPrimary bool   `json:"is_primary"`
			Status    string `json:"status"`
			CreatedAt string `json:"created_at"`
		} `json:"mailbox"`
		Quota struct {
			BaseQuantity      int `json:"base_quantity"`
			PurchasedQuantity int `json:"purchased_quantity"`
			UsedQuantity      int `json:"used_quantity"`
			AvailableQuantity int `json:"available_quantity"`
			ClaimCapacity     int `json:"claim_capacity"`
			ServiceCapacity   int `json:"service_capacity"`
			OverQuota         int `json:"over_quota"`
			Grants            []struct {
				GrantID   string `json:"grant_id"`
				Quantity  int    `json:"quantity"`
				StartsAt  string `json:"starts_at"`
				ExpiresAt string `json:"expires_at"`
				Status    string `json:"status"`
			} `json:"grants"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode claim response: %v", err)
	}
	if response.Mailbox.ID != testMailboxID.String() || response.Mailbox.Address != "clink-test@agtim.io" ||
		response.Mailbox.Prefix != "clink-test" || response.Mailbox.Domain != "agtim.io" ||
		!response.Mailbox.IsPrimary || response.Mailbox.Status != "active" ||
		response.Mailbox.CreatedAt != "2026-01-02T03:04:05.123456789Z" {
		t.Fatalf("claim mailbox = %#v", response.Mailbox)
	}
	if response.Quota.BaseQuantity != 3 || response.Quota.UsedQuantity != 1 || response.Quota.AvailableQuantity != 2 ||
		response.Quota.ClaimCapacity != 3 || response.Quota.ServiceCapacity != 3 || response.Quota.Grants == nil {
		t.Fatalf("claim quota = %#v", response.Quota)
	}
	if app.claimCalls != 1 || app.lastAgentID != testAgentID || app.lastPrefix != "clink-test" || app.lastDomain != "agtim.io" {
		t.Fatalf("claim call = %d agent=%q prefix=%q domain=%q", app.claimCalls, app.lastAgentID, app.lastPrefix, app.lastDomain)
	}

	// Omitted domain is passed as an empty string; the service applies the
	// configured default.
	recorder = perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(`{"prefix":"clink-test"}`)))
	if recorder.Code != http.StatusOK || app.lastDomain != "" {
		t.Fatalf("default-domain claim = %d domain=%q", recorder.Code, app.lastDomain)
	}

	invalidBodies := []string{
		"",
		"{",
		`{"prefix":123}`,
		`{"prefix":"a"} {"prefix":"b"}`,
		`{"prefix":"clink-test","domain":123}`,
	}
	for _, body := range invalidBodies {
		recorder := perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("body %q status = %d, want 400", body, recorder.Code)
			continue
		}
		if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != "INVALID_ARGUMENT" {
			t.Errorf("body %q code = %q", body, envelope.Error.Code)
		}
	}
	if app.claimCalls != 2 {
		t.Fatalf("invalid JSON reached the application (%d calls)", app.claimCalls)
	}

	oversized := `{"prefix":"` + strings.Repeat("a", maxJSONBodyBytes+10) + `"}`
	recorder = perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(oversized)))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON status = %d, want 413", recorder.Code)
	}
	if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != "INVALID_ARGUMENT" {
		t.Fatalf("oversized JSON code = %q", envelope.Error.Code)
	}
	if app.claimCalls != 2 {
		t.Fatalf("oversized JSON reached the application (%d calls)", app.claimCalls)
	}
}

func TestGetMailboxAndListMailboxesQuotaResponse(t *testing.T) {
	mailboxPrimary := service.Mailbox{
		ID: testMailboxID, OwnerAccountID: testAgentID, Address: "primary@agtim.io", Prefix: "primary",
		Domain: "agtim.io", IsPrimary: true, Status: service.MailboxStatusActive, CreatedAt: testHTTPNow,
	}
	mailboxSecond := service.Mailbox{
		ID: uuid.MustParse("33333333-3333-4333-8333-333333333333"), OwnerAccountID: testAgentID,
		Address: "second@agtim.io", Prefix: "second", Domain: "agtim.io", IsPrimary: false,
		Status: service.MailboxStatusReadOnly, CreatedAt: testHTTPNow.Add(time.Hour),
	}
	quota := service.Quota{
		BaseQuantity: 3, PurchasedQuantity: 20, UsedQuantity: 3, AvailableQuantity: 20,
		ClaimCapacity: 23, ServiceCapacity: 23, OverQuota: 0,
		Grants: []service.QuotaGrantView{{
			GrantID: testGrantID, Quantity: 20,
			StartsAt: testHTTPNow, ExpiresAt: testHTTPNow.Add(365 * 24 * time.Hour),
			Status: service.GrantStatusActive,
		}},
	}
	app := &stubApp{
		getMailboxFn: func(context.Context, string) (service.ClaimResult, error) {
			return service.ClaimResult{Mailbox: mailboxPrimary, Quota: quota}, nil
		},
		listMailboxesFn: func(context.Context, string) (service.MailboxList, error) {
			return service.MailboxList{Mailboxes: []service.Mailbox{mailboxPrimary, mailboxSecond}, Quota: quota}, nil
		},
		getQuotaFn: func(context.Context, string) (service.Quota, error) {
			return quota, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()

	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/mailbox", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /internal/mailbox = %d %s", recorder.Code, recorder.Body.String())
	}
	var single struct {
		Mailbox struct {
			ID        string `json:"id"`
			Address   string `json:"address"`
			IsPrimary bool   `json:"is_primary"`
			Status    string `json:"status"`
		} `json:"mailbox"`
		Quota struct {
			BaseQuantity      int `json:"base_quantity"`
			PurchasedQuantity int `json:"purchased_quantity"`
			UsedQuantity      int `json:"used_quantity"`
			AvailableQuantity int `json:"available_quantity"`
			ClaimCapacity     int `json:"claim_capacity"`
			ServiceCapacity   int `json:"service_capacity"`
			OverQuota         int `json:"over_quota"`
			Grants            []struct {
				GrantID   string `json:"grant_id"`
				Quantity  int    `json:"quantity"`
				StartsAt  string `json:"starts_at"`
				ExpiresAt string `json:"expires_at"`
				Status    string `json:"status"`
			} `json:"grants"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &single); err != nil {
		t.Fatalf("decode GET /internal/mailbox: %v", err)
	}
	if single.Mailbox.ID != testMailboxID.String() || single.Mailbox.Address != "primary@agtim.io" ||
		!single.Mailbox.IsPrimary || single.Mailbox.Status != "active" {
		t.Fatalf("GET mailbox = %#v", single.Mailbox)
	}
	if single.Quota.BaseQuantity != 3 || single.Quota.PurchasedQuantity != 20 || single.Quota.UsedQuantity != 3 ||
		single.Quota.AvailableQuantity != 20 || single.Quota.ClaimCapacity != 23 || single.Quota.ServiceCapacity != 23 ||
		single.Quota.OverQuota != 0 || len(single.Quota.Grants) != 1 ||
		single.Quota.Grants[0].GrantID != testGrantID.String() || single.Quota.Grants[0].Quantity != 20 ||
		single.Quota.Grants[0].StartsAt != "2026-01-02T03:04:05.123456789Z" ||
		single.Quota.Grants[0].ExpiresAt != "2027-01-02T03:04:05.123456789Z" || single.Quota.Grants[0].Status != "active" {
		t.Fatalf("GET mailbox quota = %#v", single.Quota)
	}

	recorder = perform(handler, authedRequest(http.MethodGet, "/internal/mailboxes", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /internal/mailboxes = %d %s", recorder.Code, recorder.Body.String())
	}
	var list struct {
		Mailboxes []struct {
			ID        string `json:"id"`
			Prefix    string `json:"prefix"`
			Status    string `json:"status"`
			IsPrimary bool   `json:"is_primary"`
		} `json:"mailboxes"`
		Quota map[string]any `json:"quota"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode GET /internal/mailboxes: %v", err)
	}
	if len(list.Mailboxes) != 2 || list.Mailboxes[0].ID != testMailboxID.String() ||
		!list.Mailboxes[0].IsPrimary || list.Mailboxes[0].Status != "active" ||
		list.Mailboxes[1].Prefix != "second" || list.Mailboxes[1].IsPrimary ||
		list.Mailboxes[1].Status != "read_only" {
		t.Fatalf("GET mailboxes = %#v", list.Mailboxes)
	}
	if list.Quota["used_quantity"] != float64(3) || list.Quota["service_capacity"] != float64(23) ||
		list.Quota["base_quantity"] != float64(3) || list.Quota["available_quantity"] != float64(20) {
		t.Fatalf("GET mailboxes quota = %#v", list.Quota)
	}
	if app.listMailboxesCalls != 1 || app.lastAgentID != testAgentID {
		t.Fatalf("ListMailboxes call = %d agent=%q", app.listMailboxesCalls, app.lastAgentID)
	}

	// Empty list serializes as [] with a quota.
	app.listMailboxesFn = func(context.Context, string) (service.MailboxList, error) {
		return service.MailboxList{Mailboxes: nil, Quota: service.Quota{BaseQuantity: 3, ServiceCapacity: 3, ClaimCapacity: 3}}, nil
	}
	empty := perform(handler, authedRequest(http.MethodGet, "/internal/mailboxes", nil))
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"mailboxes":[]`) ||
		!strings.Contains(empty.Body.String(), `"grants":[]`) || !strings.Contains(empty.Body.String(), `"quota":{`) {
		t.Fatalf("empty mailboxes body = %s", empty.Body.String())
	}

	recorder = perform(handler, authedRequest(http.MethodGet, "/internal/quota", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"quota":{`) {
		t.Fatalf("GET /internal/quota = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.getQuotaCalls != 1 || app.lastAgentID != testAgentID {
		t.Fatalf("GetQuota call = %d agent=%q", app.getQuotaCalls, app.lastAgentID)
	}
}

func TestInboxQueryMappingAndResponse(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()
	readAt := testHTTPNow.Add(time.Minute)
	mailboxID := uuid.New()
	app := &stubApp{
		listInboxFn: func(context.Context, string, service.InboxQuery) (service.InboxPage, error) {
			return service.InboxPage{
				Messages: []service.InboxMessage{
					{
						ID:             id1,
						Seq:            9,
						FromAddress:    "sender@example.com",
						FromName:       "Sender",
						To:             []string{"clink-test@agtim.xyz"},
						Subject:        "first",
						Snippet:        "first snippet",
						ReceivedAt:     testHTTPNow,
						ReadAt:         nil,
						HasAttachments: true,
					},
					{
						ID:         id2,
						Seq:        8,
						To:         nil,
						Subject:    "second",
						ReceivedAt: testHTTPNow.Add(-time.Minute),
						ReadAt:     &readAt,
						Snippet:    "",
					},
				},
				NextCursor: "opaque-next",
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/inbox?limit=7&cursor=opaque-current&unread_only=true&mailbox_id="+mailboxID.String(), nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("inbox status = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.lastQuery != (service.InboxQuery{Limit: "7", Cursor: "opaque-current", UnreadOnly: "true", MailboxID: mailboxID.String()}) {
		t.Fatalf("query passed to service = %#v", app.lastQuery)
	}
	var response struct {
		Messages []struct {
			ID             string   `json:"id"`
			From           string   `json:"from"`
			FromName       string   `json:"from_name"`
			To             []string `json:"to"`
			Subject        string   `json:"subject"`
			Snippet        string   `json:"snippet"`
			ReceivedAt     string   `json:"received_at"`
			IsRead         bool     `json:"is_read"`
			HasAttachments bool     `json:"has_attachments"`
		} `json:"messages"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode inbox response: %v", err)
	}
	if len(response.Messages) != 2 || response.NextCursor != "opaque-next" {
		t.Fatalf("inbox response = %#v", response)
	}
	first := response.Messages[0]
	if first.ID != service.ExternalMessageID(id1) || first.From != "sender@example.com" || first.FromName != "Sender" ||
		len(first.To) != 1 || first.To[0] != "clink-test@agtim.xyz" || first.Subject != "first" ||
		first.Snippet != "first snippet" || first.ReceivedAt != "2026-01-02T03:04:05.123456789Z" ||
		first.IsRead || !first.HasAttachments {
		t.Fatalf("first inbox message = %#v", first)
	}
	second := response.Messages[1]
	if !second.IsRead || second.HasAttachments || second.To == nil || len(second.To) != 0 {
		t.Fatalf("second inbox message = %#v", second)
	}
	if strings.Contains(recorder.Body.String(), "text_body") || strings.Contains(recorder.Body.String(), "cc\"") {
		t.Fatalf("inbox response leaked full-message fields: %s", recorder.Body.String())
	}

	app.listInboxFn = func(context.Context, string, service.InboxQuery) (service.InboxPage, error) {
		return service.InboxPage{}, nil
	}
	empty := perform(handler, authedRequest(http.MethodGet, "/internal/inbox", nil))
	if empty.Code != http.StatusOK {
		t.Fatalf("empty inbox status = %d", empty.Code)
	}
	if !strings.Contains(empty.Body.String(), `"messages":[]`) || !strings.Contains(empty.Body.String(), `"next_cursor":""`) {
		t.Fatalf("empty inbox body = %s", empty.Body.String())
	}
}

func TestMessageMappingAndReadFlag(t *testing.T) {
	id := uuid.New()
	mailboxID := uuid.New().String()
	readAt := testHTTPNow
	app := &stubApp{
		getMessageFn: func(context.Context, string, string, string) (service.Message, error) {
			return service.Message{
				ID:          id,
				FromAddress: "sender@example.com",
				FromName:    "Sender",
				To:          []string{"clink-test@agtim.xyz"},
				Cc:          []string{"cc@example.com"},
				Subject:     "subject",
				TextBody:    "text",
				HTMLBody:    "<p>html</p>",
				Attachments: []service.Attachment{{Filename: "a.txt", ContentType: "text/plain", Size: 3}},
				ReceivedAt:  testHTTPNow,
				ReadAt:      &readAt,
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	rawID := service.ExternalMessageID(id)
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/messages/"+rawID+"?mailbox_id="+mailboxID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("message status = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.lastMessageID != rawID || app.lastMailboxID != mailboxID {
		t.Fatalf("path id/mailbox passed to service = %q / %q, want %q / %q", app.lastMessageID, app.lastMailboxID, rawID, mailboxID)
	}
	var response struct {
		Message struct {
			ID          string               `json:"id"`
			From        string               `json:"from"`
			FromName    string               `json:"from_name"`
			To          []string             `json:"to"`
			Cc          []string             `json:"cc"`
			Subject     string               `json:"subject"`
			TextBody    string               `json:"text_body"`
			HTMLBody    string               `json:"html_body"`
			ReceivedAt  string               `json:"received_at"`
			IsRead      bool                 `json:"is_read"`
			Attachments []service.Attachment `json:"attachments"`
		} `json:"message"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode message response: %v", err)
	}
	message := response.Message
	if message.ID != rawID || message.From != "sender@example.com" || message.FromName != "Sender" ||
		len(message.To) != 1 || len(message.Cc) != 1 || message.Subject != "subject" ||
		message.TextBody != "text" || message.HTMLBody != "<p>html</p>" ||
		message.ReceivedAt != "2026-01-02T03:04:05.123456789Z" || !message.IsRead ||
		len(message.Attachments) != 1 || message.Attachments[0].Filename != "a.txt" {
		t.Fatalf("message response = %#v", message)
	}
	if strings.Contains(recorder.Body.String(), "raw_mime") || strings.Contains(recorder.Body.String(), "headers") {
		t.Fatalf("message response leaked internal fields: %s", recorder.Body.String())
	}

	// Omitted mailbox_id passes an empty string (primary mailbox default).
	recorder = perform(handler, authedRequest(http.MethodGet, "/internal/messages/"+rawID, nil))
	if recorder.Code != http.StatusOK || app.lastMailboxID != "" {
		t.Fatalf("default mailbox read = %d mailbox=%q", recorder.Code, app.lastMailboxID)
	}

	// Nil slices in the domain object must still serialize as empty JSON arrays,
	// and an unread row must report is_read=false.
	app.getMessageFn = func(context.Context, string, string, string) (service.Message, error) {
		return service.Message{ID: id, ReceivedAt: testHTTPNow}, nil
	}
	recorder = perform(handler, authedRequest(http.MethodGet, "/internal/messages/"+rawID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("minimal message status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"to":[]`) || !strings.Contains(body, `"cc":[]`) ||
		!strings.Contains(body, `"attachments":[]`) || !strings.Contains(body, `"is_read":false`) {
		t.Fatalf("minimal message body = %s", body)
	}
}

func TestMessageNotFoundMapping(t *testing.T) {
	app := &stubApp{
		getMessageFn: func(context.Context, string, string, string) (service.Message, error) {
			return service.Message{}, &service.Error{Code: service.CodeNotFound, Message: "message not found"}
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/messages/msg_missing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	envelope := decodeErrorEnvelope(t, recorder)
	if envelope.Error.Code != "NOT_FOUND" || envelope.Error.Message != "message not found" {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestServiceErrorStatusMapping(t *testing.T) {
	api := newTestAPI(&stubApp{}, nil, nil)
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantField  string
		wantMsg    string
	}{
		{name: "invalid argument", err: &service.Error{Code: service.CodeInvalidArgument, Message: "bad limit", Field: "limit"}, wantStatus: 400, wantCode: "INVALID_ARGUMENT", wantField: "limit", wantMsg: "bad limit"},
		{name: "unauthenticated", err: &service.Error{Code: service.CodeUnauthenticated, Message: "no"}, wantStatus: 401, wantCode: "UNAUTHENTICATED", wantMsg: "no"},
		{name: "not found", err: &service.Error{Code: service.CodeNotFound, Message: "gone"}, wantStatus: 404, wantCode: "NOT_FOUND", wantMsg: "gone"},
		{name: "already exists", err: &service.Error{Code: service.CodeAlreadyExists, Message: "taken", Field: "prefix"}, wantStatus: 409, wantCode: "ALREADY_EXISTS", wantField: "prefix", wantMsg: "taken"},
		{name: "quota exceeded", err: &service.Error{Code: service.CodeQuotaExceeded, Message: "full", Field: "prefix"}, wantStatus: 409, wantCode: "QUOTA_EXCEEDED", wantField: "prefix", wantMsg: "full"},
		{name: "quota exceeded on ineligible domain", err: &service.Error{Code: service.CodeQuotaExceeded, Message: "domain agtim.io requires purchased capacity", Field: "domain"}, wantStatus: 409, wantCode: "QUOTA_EXCEEDED", wantField: "domain", wantMsg: "domain agtim.io requires purchased capacity"},
		{name: "internal domain error", err: &service.Error{Code: service.CodeInternal, Message: "storage password abc"}, wantStatus: 500, wantCode: "INTERNAL", wantMsg: "internal error"},
		{name: "plain internal error", err: errors.New("storage password abc"), wantStatus: 500, wantCode: "INTERNAL", wantMsg: "internal error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			api.writeServiceError(recorder, tc.err)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			envelope := decodeErrorEnvelope(t, recorder)
			if envelope.Error.Code != tc.wantCode || envelope.Error.Field != tc.wantField || envelope.Error.Message != tc.wantMsg {
				t.Fatalf("envelope = %#v", envelope)
			}
			if strings.Contains(recorder.Body.String(), "password abc") {
				t.Fatalf("internal error leaked: %s", recorder.Body.String())
			}
		})
	}
}

func TestPanicReturnsInternalJSONError(t *testing.T) {
	app := &stubApp{
		claimFn: func(context.Context, string, string, string) (service.ClaimResult, error) {
			panic("unexpected")
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(`{"prefix":"clink-test"}`)))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	envelope := decodeErrorEnvelope(t, recorder)
	if envelope.Error.Code != "INTERNAL" || envelope.Error.Message != "internal error" {
		t.Fatalf("envelope = %#v", envelope)
	}
}
