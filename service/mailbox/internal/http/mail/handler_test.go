package mail

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
	"github.com/wujunhui99/agents_im/service/social/organizationsclient"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	testHumanInternalID = "usr_human"
	testHumanPublicID   = "hum_human"
	testOrgPublicID     = "org_aaaaaaaaaaaaaaaaaaaaaa"
	testAgentPublicID   = "agt_agent"
	testMailboxToken    = "fake-mailbox-token"
	testMailpayToken    = "fake-mailpay-token"
)

func TestMain(m *testing.M) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
}

func humanUser() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:       testHumanInternalID,
		PublicUserId: testHumanPublicID,
		Email:        "alice@example.test",
		DisplayName:  "Alice",
		AccountType:  "user",
	}
}

func agentUser() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:       "agt_internal",
		PublicUserId: testAgentPublicID,
		Email:        "alice@example.test",
		DisplayName:  "Alice Agent",
		AccountType:  "agent",
	}
}

type recordedCall struct {
	method        string
	path          string
	query         url.Values
	authorization string
	ownerID       string
	agentID       string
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
		ownerID:       r.Header.Get("X-Mail-Owner-ID"),
		agentID:       r.Header.Get("X-Agent-ID"),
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

func (f *fakeUserRPC) Calls() []*userpb.GetUserByIDRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*userpb.GetUserByIDRequest(nil), f.calls...)
}

type fakeOrganizations struct {
	organizationsclient.Organizations
	mu    sync.Mutex
	org   *orgpb.Organization
	err   error
	calls []*orgpb.GetOrganizationRequest
}

func (f *fakeOrganizations) GetOrganization(_ context.Context, in *orgpb.GetOrganizationRequest, _ ...grpc.CallOption) (*orgpb.OrganizationResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.org == nil {
		return &orgpb.OrganizationResponse{}, nil
	}
	return &orgpb.OrganizationResponse{Organization: f.org}, nil
}

func (f *fakeOrganizations) Calls() []*orgpb.GetOrganizationRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*orgpb.GetOrganizationRequest(nil), f.calls...)
}

type testEnv struct {
	svc        *ServiceContext
	mailbox    *fakeHTTPServer
	mailpay    *fakeHTTPServer
	mailboxSrv *httptest.Server
	mailpaySrv *httptest.Server
	users      *fakeUserRPC
	orgs       *fakeOrganizations
}

func newTestEnv(t *testing.T, mailboxHandler, mailpayHandler http.HandlerFunc) *testEnv {
	t.Helper()
	mailbox := &fakeHTTPServer{handler: mailboxHandler}
	mailpay := &fakeHTTPServer{handler: mailpayHandler}
	mailboxSrv := httptest.NewServer(mailbox)
	mailpaySrv := httptest.NewServer(mailpay)
	t.Cleanup(mailboxSrv.Close)
	t.Cleanup(mailpaySrv.Close)

	users := &fakeUserRPC{user: humanUser()}
	orgs := &fakeOrganizations{org: &orgpb.Organization{
		OrgId:           "1",
		PublicOrgId:     testOrgPublicID,
		Name:            "Acme Org",
		Description:     "Shared mailboxes",
		CurrentUserRole: "owner",
		MemberCount:     1,
		InviteCode:      "INVITE123",
		Status:          "active",
	}}
	svc := NewServiceContext(Config{
		MailboxURL:   mailboxSrv.URL,
		MailboxToken: testMailboxToken,
		MailpayURL:   mailpaySrv.URL,
		MailpayToken: testMailpayToken,
	}, users, orgs)
	return &testEnv{
		svc:        svc,
		mailbox:    mailbox,
		mailpay:    mailpay,
		mailboxSrv: mailboxSrv,
		mailpaySrv: mailpaySrv,
		users:      users,
		orgs:       orgs,
	}
}

func newTestEnvWithConfig(t *testing.T, cfg Config) (*ServiceContext, *fakeUserRPC) {
	t.Helper()
	users := &fakeUserRPC{user: humanUser()}
	return NewServiceContext(cfg, users, &fakeOrganizations{}), users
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

func jsonHandler(statusCode int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeRaw(w, statusCode, body)
	}
}

func requestWithClaims(
	method string,
	target string,
	body string,
	vars map[string]string,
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
	req = req.WithContext(ctx)
	if len(vars) > 0 {
		req = pathvar.WithVars(req, vars)
	}
	return req
}

func humanRequest(method, target, body string, vars map[string]string) *http.Request {
	return requestWithClaims(method, target, body, vars, testHumanInternalID, testHumanPublicID, ctxuser.AccountTypeHuman)
}

func agentTokenRequest(method, target, body string, vars map[string]string) *http.Request {
	return requestWithClaims(method, target, body, vars, testHumanInternalID, "agt_token", ctxuser.AccountTypeAgent)
}

func unauthenticatedRequest(method, target, body string, vars map[string]string) *http.Request {
	return requestWithClaims(method, target, body, vars, "", "", "")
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
		t.Fatalf("decode response envelope: %v; body=%s", err, recorder.Body.String())
	}
	return envelope
}

func requireOK(t *testing.T, recorder *httptest.ResponseRecorder) testEnvelope {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope.Code != "OK" || envelope.Message != "ok" {
		t.Fatalf("code/message = %q/%q, want OK/ok; body=%s", envelope.Code, envelope.Message, recorder.Body.String())
	}
	return envelope
}

func requireError(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantCode string) testEnvelope {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope.Code != wantCode {
		t.Fatalf("code = %q, want %q; body=%s", envelope.Code, wantCode, recorder.Body.String())
	}
	if string(envelope.Data) != "null" {
		t.Fatalf("error data = %s, want null", string(envelope.Data))
	}
	return envelope
}

var (
	varsMailbox = map[string]string{"mailbox_id": "mbx_1"}
	varsMessage = map[string]string{"mailbox_id": "mbx_1", "message_id": "msg_1"}
	varsOrder   = map[string]string{"order_id": "mord_1"}
)

func TestSummaryProxiesVerifiedHumanOwner(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailboxes":[{"id":"mbx_1","address":"alice@agtim.io"}],"quota":{"available_quantity":1}}`), nil)
	req := humanRequest(http.MethodGet, "/mail/summary", "", nil)
	req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
	req.Header.Set("X-Agent-ID", "agt_client_override")
	recorder := perform(SummaryHandler(env.svc), req)

	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"address":"alice@agtim.io"`) ||
		!strings.Contains(string(envelope.Data), `"available_quantity":1`) {
		t.Fatalf("summary data = %s", string(envelope.Data))
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/mailboxes" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailboxToken {
		t.Fatalf("mailbox Authorization = %q", call.authorization)
	}
	if call.ownerID != testHumanPublicID {
		t.Fatalf("mailbox X-Mail-Owner-ID = %q, want server-derived %q", call.ownerID, testHumanPublicID)
	}
	if call.agentID != "" {
		t.Fatalf("mailbox call must not send X-Agent-ID, got %q", call.agentID)
	}
	userCalls := env.users.Calls()
	if len(userCalls) != 1 || userCalls[0].GetUserId() != testHumanInternalID {
		t.Fatalf("GetUserByID calls = %+v", userCalls)
	}
}

func TestSummaryRejectsAgentTokensAndNonHumanAccounts(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	recorder := perform(SummaryHandler(env.svc), agentTokenRequest(http.MethodGet, "/mail/summary", "", nil))
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.users.Calls()) != 0 {
		t.Fatalf("agent token must be rejected before identity RPC")
	}

	env = newTestEnv(t, nil, nil)
	env.users.user = agentUser()
	recorder = perform(SummaryHandler(env.svc), humanRequest(http.MethodGet, "/mail/summary", "", nil))
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("non-human account must not reach mailbox")
	}
}

func TestSummaryRequiresHumanPublicID(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailboxes":[],"quota":{}}`), nil)
	req := requestWithClaims(
		http.MethodGet,
		"/mail/summary",
		"",
		nil,
		testHumanInternalID,
		"",
		ctxuser.AccountTypeHuman,
	)
	recorder := perform(SummaryHandler(env.svc), req)
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("human without a public id must not reach mailbox")
	}
}

func TestClaimMailboxProxiesPrefixAndDomain(t *testing.T) {
	responseBody := `{"mailbox":{"id":"mbx_1","address":"alice@agtim.io","is_primary":true},"quota":{"available_quantity":1}}`
	cases := []struct {
		name       string
		body       string
		wantKeys   int
		wantDomain string
	}{
		{name: "with domain", body: `{"prefix":"alice","domain":"agtim.io"}`, wantKeys: 2, wantDomain: "agtim.io"},
		{name: "without domain", body: `{"prefix":"alice"}`, wantKeys: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, jsonHandler(http.StatusOK, responseBody), nil)
			req := humanRequest(http.MethodPost, "/mail/mailboxes", tc.body, nil)
			req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
			req.Header.Set("X-Agent-ID", "agt_client_override")
			recorder := perform(ClaimMailboxHandler(env.svc), req)

			envelope := requireOK(t, recorder)
			if !strings.Contains(string(envelope.Data), `"address":"alice@agtim.io"`) {
				t.Fatalf("claim data = %s", string(envelope.Data))
			}
			call := env.mailbox.LastCall(t)
			if call.method != http.MethodPost || call.path != "/internal/mailboxes/claim" {
				t.Fatalf("mailbox call = %s %s", call.method, call.path)
			}
			if call.authorization != "Bearer "+testMailboxToken || call.ownerID != testHumanPublicID {
				t.Fatalf("mailbox auth/owner = %q/%q", call.authorization, call.ownerID)
			}
			if call.agentID != "" {
				t.Fatalf("claim must not send X-Agent-ID, got %q", call.agentID)
			}
			var forwarded map[string]any
			if err := json.Unmarshal(call.body, &forwarded); err != nil {
				t.Fatalf("decode forwarded body: %v", err)
			}
			if len(forwarded) != tc.wantKeys || forwarded["prefix"] != "alice" {
				t.Fatalf("forwarded body = %v", forwarded)
			}
			if tc.wantDomain != "" && forwarded["domain"] != tc.wantDomain {
				t.Fatalf("forwarded domain = %v", forwarded["domain"])
			}
			if _, present := forwarded["domain"]; tc.wantDomain == "" && present {
				t.Fatalf("empty domain must be omitted, got %v", forwarded)
			}
		})
	}
}

func TestClaimMailboxRejectsClientSuppliedIdentityOrQuota(t *testing.T) {
	cases := []string{
		`{"prefix":"alice","agent_id":"agt_attacker"}`,
		`{"prefix":"alice","owner_account_id":"hum_attacker"}`,
		`{"prefix":"alice","quota":99}`,
	}
	for _, body := range cases {
		t.Run(body, func(t *testing.T) {
			env := newTestEnv(t, jsonHandler(http.StatusOK, `{}`), nil)
			recorder := perform(ClaimMailboxHandler(env.svc), humanRequest(http.MethodPost, "/mail/mailboxes", body, nil))
			requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
			if len(env.mailbox.Calls()) != 0 {
				t.Fatalf("invalid claim body must not reach mailbox")
			}
		})
	}
}

func TestClaimMailboxPreservesDomainConflictErrors(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantCode    string
		wantMessage string
		wantField   string
	}{
		{
			name:        "quota exceeded",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"QUOTA_EXCEEDED","message":"mailbox quota exceeded","field":"prefix"}}`,
			wantCode:    "QUOTA_EXCEEDED",
			wantMessage: "mailbox quota exceeded",
			wantField:   "prefix",
		},
		{
			name:        "free suffix exhausted",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"QUOTA_EXCEEDED","message":"the free mailbox quota for agtsi.xyz is already used","field":"domain"}}`,
			wantCode:    "QUOTA_EXCEEDED",
			wantMessage: "the free mailbox quota for agtsi.xyz is already used",
			wantField:   "domain",
		},
		{
			name:        "address already exists",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"ALREADY_EXISTS","message":"mailbox address already exists","field":"prefix"}}`,
			wantCode:    "ALREADY_EXISTS",
			wantMessage: "mailbox address already exists",
			wantField:   "prefix",
		},
		{
			name:        "invalid prefix",
			status:      http.StatusBadRequest,
			body:        `{"error":{"code":"INVALID_ARGUMENT","message":"prefix is invalid","field":"domain"}}`,
			wantCode:    "INVALID_ARGUMENT",
			wantMessage: "prefix is invalid",
			wantField:   "domain",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, jsonHandler(tc.status, tc.body), nil)
			recorder := perform(ClaimMailboxHandler(env.svc), humanRequest(
				http.MethodPost,
				"/mail/mailboxes",
				`{"prefix":"alice"}`,
				nil,
			))
			envelope := requireError(t, recorder, tc.status, tc.wantCode)
			if envelope.Message != tc.wantMessage || envelope.Field != tc.wantField {
				t.Fatalf("message/field = %q/%q, want %q/%q", envelope.Message, envelope.Field, tc.wantMessage, tc.wantField)
			}
			if strings.Contains(recorder.Body.String(), testMailboxToken) {
				t.Fatalf("response leaked internal token: %s", recorder.Body.String())
			}
		})
	}
}

func TestMailboxInternalAuthFailureIsServiceUnavailable(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusUnauthorized,
		`{"error":{"code":"UNAUTHENTICATED","message":"invalid internal token `+testMailboxToken+`"}}`), nil)
	recorder := perform(ClaimMailboxHandler(env.svc), humanRequest(
		http.MethodPost,
		"/mail/mailboxes",
		`{"prefix":"alice"}`,
		nil,
	))
	envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	if envelope.Message != "mailbox service is unavailable" || envelope.Field != "" {
		t.Fatalf("message/field = %q/%q", envelope.Message, envelope.Field)
	}
	if strings.Contains(recorder.Body.String(), testMailboxToken) {
		t.Fatalf("response leaked internal token: %s", recorder.Body.String())
	}
}

func TestClaimMailboxRejectsOversizedBody(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	body := `{"prefix":"` + strings.Repeat("a", maxRequestBodyBytes+1024) + `"}`
	recorder := perform(ClaimMailboxHandler(env.svc), humanRequest(
		http.MethodPost,
		"/mail/mailboxes",
		body,
		nil,
	))
	envelope := requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
	if envelope.Message != "request body is too large" {
		t.Fatalf("message = %q", envelope.Message)
	}
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("oversized body must not reach mailbox")
	}
}

func TestMailDomainsProxiesHumanOwner(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK,
		`{"domains":["agtim.io","agenticim.xyz","agtrsi.xyz","agtsi.xyz"],"default_domain":"agtim.io"}`), nil)
	req := humanRequest(http.MethodGet, "/mail/domains", "", nil)
	req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
	req.Header.Set("X-Agent-ID", "agt_client_override")
	recorder := perform(DomainsHandler(env.svc), req)

	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"agenticim.xyz"`) ||
		!strings.Contains(string(envelope.Data), `"agtsi.xyz"`) ||
		!strings.Contains(string(envelope.Data), `"default_domain":"agtim.io"`) {
		t.Fatalf("domains data = %s", string(envelope.Data))
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/domains" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailboxToken || call.ownerID != testHumanPublicID {
		t.Fatalf("mailbox auth/owner = %q/%q", call.authorization, call.ownerID)
	}
	if call.agentID != "" {
		t.Fatalf("domains must not send X-Agent-ID, got %q", call.agentID)
	}
}

func TestInboxProxiesQueryAndMessages(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK,
		`{"messages":[{"id":"msg_1","subject":"Hello","is_read":false}],"next_cursor":"next_page"}`), nil)
	req := humanRequest(
		http.MethodGet,
		"/mail/mailboxes/mbx_1/messages?limit=5&cursor=abc&unread_only=true",
		"",
		varsMailbox,
	)
	req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
	req.Header.Set("X-Agent-ID", "agt_client_override")
	recorder := perform(ListMessagesHandler(env.svc), req)

	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"subject":"Hello"`) ||
		!strings.Contains(string(envelope.Data), `"next_cursor":"next_page"`) {
		t.Fatalf("inbox data = %s", string(envelope.Data))
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/inbox" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailboxToken || call.ownerID != testHumanPublicID {
		t.Fatalf("mailbox auth/owner = %q/%q", call.authorization, call.ownerID)
	}
	if call.agentID != "" {
		t.Fatalf("inbox must not send X-Agent-ID, got %q", call.agentID)
	}
	if got := call.query.Get("mailbox_id"); got != "mbx_1" {
		t.Fatalf("mailbox_id = %q, want mbx_1", got)
	}
	if call.query.Get("limit") != "5" || call.query.Get("cursor") != "abc" || call.query.Get("unread_only") != "true" {
		t.Fatalf("forwarded query = %v", call.query)
	}
}

func TestInboxDefaultLimitAndBoundary(t *testing.T) {
	cases := []struct {
		name       string
		target     string
		wantLimit  string
		wantUnread string
	}{
		{name: "default limit", target: "/mail/mailboxes/mbx_1/messages", wantLimit: "20", wantUnread: "false"},
		{name: "max limit", target: "/mail/mailboxes/mbx_1/messages?limit=50&unread_only=1", wantLimit: "50", wantUnread: "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, jsonHandler(http.StatusOK, `{"messages":[],"next_cursor":""}`), nil)
			recorder := perform(ListMessagesHandler(env.svc), humanRequest(http.MethodGet, tc.target, "", varsMailbox))
			requireOK(t, recorder)
			call := env.mailbox.LastCall(t)
			if call.query.Get("limit") != tc.wantLimit || call.query.Get("unread_only") != tc.wantUnread {
				t.Fatalf("forwarded query = %v, want limit=%s unread_only=%s", call.query, tc.wantLimit, tc.wantUnread)
			}
			if _, present := call.query["cursor"]; present {
				t.Fatalf("empty cursor must be omitted, got %v", call.query)
			}
		})
	}
}

func TestInboxRejectsInvalidQuery(t *testing.T) {
	cases := []string{"limit=0", "limit=51", "limit=abc", "limit=-1", "unread_only=maybe"}
	for _, rawQuery := range cases {
		t.Run(rawQuery, func(t *testing.T) {
			env := newTestEnv(t, nil, nil)
			recorder := perform(ListMessagesHandler(env.svc), humanRequest(
				http.MethodGet,
				"/mail/mailboxes/mbx_1/messages?"+rawQuery,
				"",
				varsMailbox,
			))
			requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
			if len(env.mailbox.Calls()) != 0 {
				t.Fatalf("invalid query must not reach mailbox")
			}
		})
	}
}

func TestInboxRequiresMailboxID(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"messages":[]}`), nil)
	recorder := perform(ListMessagesHandler(env.svc), humanRequest(
		http.MethodGet,
		"/mail/mailboxes//messages",
		"",
		map[string]string{"mailbox_id": "  "},
	))
	envelope := requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
	if !strings.Contains(envelope.Message, "mailbox_id") {
		t.Fatalf("message = %q, want it to mention mailbox_id", envelope.Message)
	}
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("missing mailbox id must not reach mailbox")
	}
}

func TestInboxPreservesMailboxNotFound(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusNotFound,
		`{"error":{"code":"NOT_FOUND","message":"mailbox not found"}}`), nil)
	recorder := perform(ListMessagesHandler(env.svc), humanRequest(
		http.MethodGet,
		"/mail/mailboxes/mbx_1/messages",
		"",
		varsMailbox,
	))
	envelope := requireError(t, recorder, http.StatusNotFound, "NOT_FOUND")
	if envelope.Message != "mailbox not found" {
		t.Fatalf("message = %q", envelope.Message)
	}
}

func TestGetMessageProxiesMailboxIDAndReturnsMessage(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK,
		`{"message":{"id":"msg_1","subject":"Hello","text_body":"body","is_read":true}}`), nil)
	req := humanRequest(
		http.MethodGet,
		"/mail/mailboxes/mbx_1/messages/msg_1",
		"",
		varsMessage,
	)
	req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
	req.Header.Set("X-Agent-ID", "agt_client_override")
	recorder := perform(GetMessageHandler(env.svc), req)

	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"subject":"Hello"`) {
		t.Fatalf("message data = %s", string(envelope.Data))
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/messages/msg_1" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if got := call.query.Get("mailbox_id"); got != "mbx_1" {
		t.Fatalf("mailbox_id = %q, want mbx_1", got)
	}
	if call.authorization != "Bearer "+testMailboxToken || call.ownerID != testHumanPublicID {
		t.Fatalf("mailbox auth/owner = %q/%q", call.authorization, call.ownerID)
	}
	if call.agentID != "" {
		t.Fatalf("message read must not send X-Agent-ID, got %q", call.agentID)
	}
}

func TestGetMessageUnknownStaysNotFound(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusNotFound,
		`{"error":{"code":"NOT_FOUND","message":"message not found"}}`), nil)
	recorder := perform(GetMessageHandler(env.svc), humanRequest(
		http.MethodGet,
		"/mail/mailboxes/mbx_1/messages/msg_1",
		"",
		varsMessage,
	))
	envelope := requireError(t, recorder, http.StatusNotFound, "NOT_FOUND")
	if envelope.Message != "message not found" {
		t.Fatalf("message = %q", envelope.Message)
	}
}

func TestPlansIsPublicAndStripsUnknownCatalogFields(t *testing.T) {
	env := newTestEnv(t, nil, jsonHandler(http.StatusOK, `{
		"unit_price_usd":"0.20",
		"min_quantity":20,
		"term_months":12,
		"currency":"USD",
		"providers":[{"id":"waffo","label":"Waffo","available":true,"secret_provider_key":"sk_live_should_not_leak"}],
		"default_provider":"waffo",
		"secret_provider_key":"sk_live_should_not_leak"
	}`))
	recorder := perform(PlansHandler(env.svc), httptest.NewRequest(http.MethodGet, "/mail/plans", nil))

	envelope := requireOK(t, recorder)
	var plans Plans
	if err := json.Unmarshal(envelope.Data, &plans); err != nil {
		t.Fatalf("decode plans: %v", err)
	}
	if plans.UnitPriceUSD != "0.20" || plans.MinQuantity != 20 || plans.TermMonths != 12 ||
		plans.Currency != "USD" || plans.DefaultProvider != "waffo" {
		t.Fatalf("plans = %+v", plans)
	}
	if len(plans.Providers) != 1 || plans.Providers[0].ID != "waffo" ||
		plans.Providers[0].Label != "Waffo" || !plans.Providers[0].Available {
		t.Fatalf("providers = %+v", plans.Providers)
	}
	if strings.Contains(recorder.Body.String(), "secret_provider_key") || strings.Contains(recorder.Body.String(), "sk_live") {
		t.Fatalf("plans leaked internal provider fields: %s", recorder.Body.String())
	}
	call := env.mailpay.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/mailpay/catalog" {
		t.Fatalf("mailpay call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailpayToken || call.ownerID != "" || call.agentID != "" {
		t.Fatalf("mailpay auth/headers = %q owner:%q agent:%q", call.authorization, call.ownerID, call.agentID)
	}
	if len(env.users.Calls()) != 0 {
		t.Fatalf("public plans must not call identity RPC")
	}
}

func TestPlansUnavailableReturns503(t *testing.T) {
	t.Run("mailpay unreachable", func(t *testing.T) {
		svc, _ := newTestEnvWithConfig(t, Config{
			MailboxURL:   "http://127.0.0.1:1",
			MailboxToken: testMailboxToken,
			MailpayURL:   closedBaseURL(t),
			MailpayToken: testMailpayToken,
		})
		recorder := perform(PlansHandler(svc), httptest.NewRequest(http.MethodGet, "/mail/plans", nil))
		envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
		if envelope.Message != "mailpay is unavailable" {
			t.Fatalf("message = %q", envelope.Message)
		}
		if strings.Contains(recorder.Body.String(), testMailpayToken) {
			t.Fatalf("response leaked internal token: %s", recorder.Body.String())
		}
	})

	t.Run("mailpay not configured", func(t *testing.T) {
		svc, _ := newTestEnvWithConfig(t, Config{
			MailboxURL:   "http://127.0.0.1:1",
			MailboxToken: testMailboxToken,
			MailpayURL:   "http://127.0.0.1:1",
			MailpayToken: "",
		})
		recorder := perform(PlansHandler(svc), httptest.NewRequest(http.MethodGet, "/mail/plans", nil))
		envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
		if envelope.Message != "mailpay is not configured" {
			t.Fatalf("message = %q", envelope.Message)
		}
	})
}

func TestCreateOrderBindsBuyerAndOwnerFromSession(t *testing.T) {
	env := newTestEnv(t, nil, jsonHandler(http.StatusOK, `{"order":{
		"id":"mord_1",
		"buyer_account_id":"`+testHumanPublicID+`",
		"owner_account_id":"`+testHumanPublicID+`",
		"quantity":20,
		"unit_price_usd":"0.20",
		"amount_usd":"4.00",
		"currency":"USD",
		"term_months":12,
		"provider":"waffo",
		"status":"pending",
		"checkout_url":"https://pay.example/checkout",
		"expires_at":"2026-01-02T00:00:00Z",
		"created_at":"2026-01-01T00:00:00Z",
		"paid_at":null,
		"granted_at":null
	}}`))
	recorder := perform(CreateOrderHandler(env.svc), humanRequest(
		http.MethodPost,
		"/mail/orders",
		`{"quantity":20,"provider":"waffo"}`,
		nil,
	))

	envelope := requireOK(t, recorder)
	var data struct {
		Order *Order `json:"order"`
	}
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Order == nil || data.Order.ID != "mord_1" || data.Order.BuyerAccountID != testHumanPublicID ||
		data.Order.OwnerAccountID != testHumanPublicID ||
		data.Order.AmountUSD != "4.00" || data.Order.Status != "pending" {
		t.Fatalf("order = %+v", data.Order)
	}
	if data.Order.CheckoutURL == nil || *data.Order.CheckoutURL != "https://pay.example/checkout" {
		t.Fatalf("checkout_url = %v", data.Order.CheckoutURL)
	}
	if data.Order.PaidAt != nil {
		t.Fatalf("null paid_at should stay omitted, got %v", *data.Order.PaidAt)
	}

	call := env.mailpay.LastCall(t)
	if call.method != http.MethodPost || call.path != "/internal/mailpay/orders" {
		t.Fatalf("mailpay call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailpayToken || call.ownerID != "" || call.agentID != "" {
		t.Fatalf("mailpay auth/headers = %q owner:%q agent:%q", call.authorization, call.ownerID, call.agentID)
	}
	var forwarded map[string]any
	if err := json.Unmarshal(call.body, &forwarded); err != nil {
		t.Fatalf("decode forwarded order body: %v", err)
	}
	if len(forwarded) != 5 ||
		forwarded["buyer_account_id"] != testHumanPublicID ||
		forwarded["buyer_email"] != "alice@example.test" ||
		forwarded["owner_account_id"] != testHumanPublicID ||
		forwarded["quantity"] != float64(20) ||
		forwarded["provider"] != "waffo" {
		t.Fatalf("forwarded order body = %v", forwarded)
	}
	if _, present := forwarded["agent_id"]; present {
		t.Fatalf("order must not send legacy agent_id: %v", forwarded)
	}
	if _, present := forwarded["unit_price_usd"]; present {
		t.Fatalf("client/order price must never be forwarded from the browser: %v", forwarded)
	}
}

func TestCreateOrderRejectsClientSuppliedBuyerOwnerAndPrice(t *testing.T) {
	cases := []string{
		`{"quantity":20,"provider":"waffo","buyer_account_id":"hum_attacker"}`,
		`{"quantity":20,"provider":"waffo","buyer_email":"attacker@example.test"}`,
		`{"quantity":20,"provider":"waffo","owner_account_id":"hum_attacker"}`,
		`{"quantity":20,"provider":"waffo","agent_id":"agt_attacker"}`,
		`{"quantity":20,"provider":"waffo","unit_price_usd":"0.00"}`,
		`{"quantity":20,"provider":"waffo","amount_usd":"0.00"}`,
	}
	for _, body := range cases {
		t.Run(body, func(t *testing.T) {
			env := newTestEnv(t, nil, nil)
			recorder := perform(CreateOrderHandler(env.svc), humanRequest(
				http.MethodPost,
				"/mail/orders",
				body,
				nil,
			))
			requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
			if len(env.mailpay.Calls()) != 0 {
				t.Fatalf("invalid order body must not reach mailpay")
			}
		})
	}
}

func TestCreateOrderRequiresHumanWithPublicID(t *testing.T) {
	t.Run("agent token", func(t *testing.T) {
		env := newTestEnv(t, nil, nil)
		recorder := perform(CreateOrderHandler(env.svc), agentTokenRequest(
			http.MethodPost,
			"/mail/orders",
			`{"quantity":20,"provider":"waffo"}`,
			nil,
		))
		requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
		if len(env.mailpay.Calls()) != 0 {
			t.Fatalf("agent token must not create orders")
		}
	})

	t.Run("human without public id", func(t *testing.T) {
		env := newTestEnv(t, nil, nil)
		req := requestWithClaims(
			http.MethodPost,
			"/mail/orders",
			`{"quantity":20,"provider":"waffo"}`,
			nil,
			testHumanInternalID,
			"",
			ctxuser.AccountTypeHuman,
		)
		recorder := perform(CreateOrderHandler(env.svc), req)
		requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
		if len(env.mailpay.Calls()) != 0 {
			t.Fatalf("unmapped human must not create orders")
		}
	})
}

func TestGetOrderChecksBuyer(t *testing.T) {
	t.Run("own order", func(t *testing.T) {
		env := newTestEnv(t, nil, jsonHandler(http.StatusOK,
			`{"order":{"id":"mord_1","buyer_account_id":"`+testHumanPublicID+`","owner_account_id":"`+testHumanPublicID+`","status":"granted"}}`))
		recorder := perform(GetOrderHandler(env.svc), humanRequest(
			http.MethodGet,
			"/mail/orders/mord_1",
			"",
			varsOrder,
		))
		envelope := requireOK(t, recorder)
		if !strings.Contains(string(envelope.Data), `"id":"mord_1"`) ||
			!strings.Contains(string(envelope.Data), `"owner_account_id":"`+testHumanPublicID+`"`) ||
			!strings.Contains(string(envelope.Data), `"status":"granted"`) {
			t.Fatalf("order data = %s", string(envelope.Data))
		}
		call := env.mailpay.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/mailpay/orders/mord_1" {
			t.Fatalf("mailpay call = %s %s", call.method, call.path)
		}
		if call.authorization != "Bearer "+testMailpayToken {
			t.Fatalf("mailpay Authorization = %q", call.authorization)
		}
	})

	t.Run("other human's order", func(t *testing.T) {
		env := newTestEnv(t, nil, jsonHandler(http.StatusOK,
			`{"order":{"id":"mord_1","buyer_account_id":"hum_other","owner_account_id":"hum_other","status":"granted"}}`))
		recorder := perform(GetOrderHandler(env.svc), humanRequest(
			http.MethodGet,
			"/mail/orders/mord_1",
			"",
			varsOrder,
		))
		envelope := requireError(t, recorder, http.StatusNotFound, "NOT_FOUND")
		if envelope.Message != "order not found" {
			t.Fatalf("message = %q", envelope.Message)
		}
		if strings.Contains(recorder.Body.String(), "hum_other") {
			t.Fatalf("mismatched order must not leak: %s", recorder.Body.String())
		}
	})

	t.Run("mailpay order not found", func(t *testing.T) {
		env := newTestEnv(t, nil, jsonHandler(http.StatusNotFound,
			`{"error":{"code":"NOT_FOUND","message":"order not found"}}`))
		recorder := perform(GetOrderHandler(env.svc), humanRequest(
			http.MethodGet,
			"/mail/orders/mord_1",
			"",
			varsOrder,
		))
		envelope := requireError(t, recorder, http.StatusNotFound, "NOT_FOUND")
		if envelope.Message != "order not found" {
			t.Fatalf("message = %q", envelope.Message)
		}
	})
}

func TestProtectedMailHandlersRequireLogin(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{}`), jsonHandler(http.StatusOK, `{}`))
	cases := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		target  string
		body    string
		vars    map[string]string
	}{
		{name: "summary", handler: SummaryHandler(env.svc), method: http.MethodGet, target: "/mail/summary"},
		{name: "claim mailbox", handler: ClaimMailboxHandler(env.svc), method: http.MethodPost, target: "/mail/mailboxes", body: `{"prefix":"alice"}`},
		{name: "list domains", handler: DomainsHandler(env.svc), method: http.MethodGet, target: "/mail/domains"},
		{name: "list messages", handler: ListMessagesHandler(env.svc), method: http.MethodGet, target: "/mail/mailboxes/mbx_1/messages", vars: varsMailbox},
		{name: "get message", handler: GetMessageHandler(env.svc), method: http.MethodGet, target: "/mail/mailboxes/mbx_1/messages/msg_1", vars: varsMessage},
		{name: "create order", handler: CreateOrderHandler(env.svc), method: http.MethodPost, target: "/mail/orders", body: `{"quantity":20,"provider":"waffo"}`},
		{name: "get order", handler: GetOrderHandler(env.svc), method: http.MethodGet, target: "/mail/orders/mord_1", vars: varsOrder},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := perform(tc.handler, unauthenticatedRequest(tc.method, tc.target, tc.body, tc.vars))
			requireError(t, recorder, http.StatusUnauthorized, "UNAUTHENTICATED")
		})
	}
	if len(env.users.Calls()) != 0 {
		t.Fatalf("unauthenticated requests must not call identity RPC")
	}
	if len(env.mailbox.Calls()) != 0 || len(env.mailpay.Calls()) != 0 {
		t.Fatalf("unauthenticated requests must not call internal APIs")
	}
}

func TestMailBackendsUnavailableReturn503(t *testing.T) {
	t.Run("mailbox unreachable", func(t *testing.T) {
		svc, _ := newTestEnvWithConfig(t, Config{
			MailboxURL:   closedBaseURL(t),
			MailboxToken: testMailboxToken,
			MailpayURL:   "http://127.0.0.1:1",
			MailpayToken: testMailpayToken,
		})
		recorder := perform(SummaryHandler(svc), humanRequest(
			http.MethodGet,
			"/mail/summary",
			"",
			nil,
		))
		envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
		if envelope.Message != "mailbox service is unavailable" {
			t.Fatalf("message = %q", envelope.Message)
		}
		if strings.Contains(recorder.Body.String(), testMailboxToken) {
			t.Fatalf("response leaked internal token: %s", recorder.Body.String())
		}
	})

	t.Run("mailpay unreachable for order creation", func(t *testing.T) {
		svc, _ := newTestEnvWithConfig(t, Config{
			MailboxURL:   "http://127.0.0.1:1",
			MailboxToken: testMailboxToken,
			MailpayURL:   closedBaseURL(t),
			MailpayToken: testMailpayToken,
		})
		recorder := perform(CreateOrderHandler(svc), humanRequest(
			http.MethodPost,
			"/mail/orders",
			`{"quantity":20,"provider":"waffo"}`,
			nil,
		))
		envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
		if envelope.Message != "mailpay is unavailable" {
			t.Fatalf("message = %q", envelope.Message)
		}
	})

	t.Run("mailpay unreachable for order lookup", func(t *testing.T) {
		svc, _ := newTestEnvWithConfig(t, Config{
			MailboxURL:   "http://127.0.0.1:1",
			MailboxToken: testMailboxToken,
			MailpayURL:   closedBaseURL(t),
			MailpayToken: testMailpayToken,
		})
		recorder := perform(GetOrderHandler(svc), humanRequest(
			http.MethodGet,
			"/mail/orders/mord_1",
			"",
			varsOrder,
		))
		envelope := requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
		if envelope.Message != "mailpay is unavailable" {
			t.Fatalf("message = %q", envelope.Message)
		}
	})
}

func TestIdentityFailureMapsToServiceUnavailable(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	env.users.err = status.Error(codes.Unavailable, "identity down")
	recorder := perform(SummaryHandler(env.svc), humanRequest(http.MethodGet, "/mail/summary", "", nil))
	requireError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
}
