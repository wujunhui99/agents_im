package gateway_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
)

func (e *testEnv) restCall(t *testing.T, method, path, accessToken, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

type restErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	} `json:"error"`
}

func decodeRESTError(t *testing.T, rec *httptest.ResponseRecorder) restErrorBody {
	t.Helper()
	var body restErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode REST error body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestMailRESTAuthenticationAndScopes(t *testing.T) {
	env := newTestEnv(t)

	rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "UNAUTHENTICATED" {
		t.Fatalf("no-token error = %+v", body)
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes", "not-a-jwt", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("garbage token = %d %s", rec.Code, rec.Body.String())
	}

	wrongAudience, _, err := env.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: testAgentID, ClientID: testClient, Audience: "https://other.example",
		Issuer: testIssuer, Scope: "mcp:mail.read", TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes", wrongAudience, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong audience = %d %s", rec.Code, rec.Body.String())
	}

	revoked := newTestEnvWithRevocation(t, revocationFake{active: false})
	rec = revoked.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes", revoked.accessToken(t, "mcp:mail.read"), "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token = %d %s", rec.Code, rec.Body.String())
	}

	readToken := env.accessToken(t, "mcp:mail.read")
	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", readToken, `{"prefix":"fresh-box"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("claim with read scope = %d %s", rec.Code, rec.Body.String())
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, `scope="mcp:mail.write"`) {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "insufficient_scope" {
		t.Fatalf("insufficient scope error = %+v", body)
	}

	writeToken := env.accessToken(t, "mcp:mail.write")
	for _, path := range []string{"/agent/mailbox/v1/mailboxes", "/agent/mailbox/v1/domains", "/agent/mailbox/v1/quota", "/agent/mailbox/v1/mailboxes/mbx_1/messages", "/agent/mailbox/v1/mailboxes/mbx_1/messages/msg_1"} {
		rec = env.restCall(t, http.MethodGet, path, writeToken, "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s with write-only scope = %d %s", path, rec.Code, rec.Body.String())
		}
		if challenge := rec.Header().Get("WWW-Authenticate"); !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, `scope="mcp:mail.read"`) {
			t.Fatalf("GET %s WWW-Authenticate = %q", path, challenge)
		}
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST auth failures must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}

func TestMailRESTListsMailboxesAndQuota(t *testing.T) {
	env := newTestEnv(t)
	primary := defaultPrimaryMailbox()
	secondary := backend.Mailbox{
		ID: "mbx_secondary", Address: "clink-ops@agtim.io", Prefix: "clink-ops", Domain: "agtim.io",
		IsPrimary: false, Status: "read_only", CreatedAt: "2026-12-29T10:00:00Z",
	}
	env.mail.mailboxes = []backend.Mailbox{primary, secondary}
	env.mail.quota = &backend.MailQuota{
		BaseQuantity: 2, PurchasedQuantity: 20, UsedQuantity: 2, AvailableQuantity: 20,
		ClaimCapacity: 2, ServiceCapacity: 22, OverQuota: 0,
		Grants: []backend.MailGrant{{GrantID: "grant_1", Quantity: 20, StartsAt: "2026-12-29T00:00:00Z", ExpiresAt: "2027-01-29T00:00:00Z", Status: "active"}},
	}
	tokenValue := env.accessToken(t, "mcp:mail.read")

	rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list mailboxes = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
	}
	var list struct {
		Mailboxes []map[string]any `json:"mailboxes"`
		Quota     map[string]any   `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list mailboxes: %v", err)
	}
	if len(list.Mailboxes) != 2 || list.Mailboxes[0]["address"] != "clink-test@agtim.io" || list.Mailboxes[1]["id"] != "mbx_secondary" {
		t.Fatalf("mailboxes = %v", list.Mailboxes)
	}
	if list.Quota["base_quantity"] != float64(2) || list.Quota["available_quantity"] != float64(20) || list.Quota["service_capacity"] != float64(22) {
		t.Fatalf("quota = %v", list.Quota)
	}
	if grants, _ := list.Quota["grants"].([]any); len(grants) != 1 {
		t.Fatalf("grants = %v", list.Quota["grants"])
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatalf("list mailboxes agent = %q", env.mail.lastAgentID)
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/domains", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("domains = %d %s", rec.Code, rec.Body.String())
	}
	var domains struct {
		Domains       []string `json:"domains"`
		DefaultDomain string   `json:"default_domain"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &domains); err != nil {
		t.Fatalf("decode domains: %v", err)
	}
	if len(domains.Domains) != 3 || domains.Domains[1] != "agenticim.xyz" || domains.Domains[2] != "agtrsi.xyz" || domains.DefaultDomain != "agtim.io" {
		t.Fatalf("domains = %+v", domains)
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/quota", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("quota = %d %s", rec.Code, rec.Body.String())
	}
	var quota struct {
		Quota map[string]any `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &quota); err != nil {
		t.Fatalf("decode quota: %v", err)
	}
	if quota.Quota["used_quantity"] != float64(2) || quota.Quota["over_quota"] != float64(0) || quota.Quota["claim_capacity"] != float64(2) {
		t.Fatalf("quota = %v", quota.Quota)
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST calls must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}

func TestMailRESTClaimsMailbox(t *testing.T) {
	env := newTestEnv(t)
	tokenValue := env.accessToken(t, "mcp:mail.write")

	rec := env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", tokenValue, `{"prefix":"fresh-box","domain":"mail.example"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	var claimed struct {
		Mailbox map[string]any `json:"mailbox"`
		Quota   map[string]any `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &claimed); err != nil {
		t.Fatalf("decode claim: %v", err)
	}
	if claimed.Mailbox["address"] != "fresh-box@mail.example" || claimed.Mailbox["domain"] != "mail.example" {
		t.Fatalf("claimed mailbox = %v", claimed.Mailbox)
	}
	if claimed.Quota["available_quantity"] != float64(1) {
		t.Fatalf("claimed quota = %v", claimed.Quota)
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastPrefix != "fresh-box" || env.mail.lastDomain != "mail.example" {
		t.Fatalf("claim backend args = agent:%q prefix:%q domain:%q", env.mail.lastAgentID, env.mail.lastPrefix, env.mail.lastDomain)
	}

	// Omitting domain passes an empty domain so the mailbox service picks its default.
	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", tokenValue, `{"prefix":"fresh-box"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim without domain = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastDomain != "" {
		t.Fatalf("omitted domain = %q, want empty", env.mail.lastDomain)
	}

	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", tokenValue, `{"prefix":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d %s", rec.Code, rec.Body.String())
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "INVALID_ARGUMENT" {
		t.Fatalf("malformed body error = %+v", body)
	}

	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", tokenValue, `{"prefix":"  "}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blank prefix = %d %s", rec.Code, rec.Body.String())
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "INVALID_ARGUMENT" || body.Error.Field != "prefix" {
		t.Fatalf("blank prefix error = %+v", body)
	}

	env.mail.claimErr = backendErrQuota()
	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/mailboxes", tokenValue, `{"prefix":"fresh-box"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("quota exceeded = %d %s", rec.Code, rec.Body.String())
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "QUOTA_EXCEEDED" || body.Error.Field != "prefix" || !strings.Contains(body.Error.Message, "quota") {
		t.Fatalf("quota exceeded error = %+v", body)
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST calls must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}

// backendErrQuota mirrors the mailbox service's 409 QUOTA_EXCEEDED envelope
// after transport mapping, keeping the request field.
func backendErrQuota() error {
	return apperror.New(backend.CodeQuotaExceeded, "mailbox quota exceeded").WithField("prefix")
}

func TestMailRESTInboxAndReadEmail(t *testing.T) {
	env := newTestEnv(t)
	env.mail.page = &backend.MailInboxPage{
		Messages:   []backend.MailSummary{{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.io"}, Subject: "Clink OTP", Snippet: "code", ReceivedAt: "2026-12-28T19:01:00Z"}},
		NextCursor: "c2VxOjE=",
	}
	env.mail.message = &backend.MailMessage{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.io"}, Subject: "Clink OTP", TextBody: "code 123456", IsRead: true, CC: []string{}, Attachments: []backend.MailAttachment{}}
	tokenValue := env.accessToken(t, "mcp:mail.read")

	rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_1/messages?limit=10&cursor=abc&unread_only=true", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list messages = %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Messages   []map[string]any `json:"messages"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0]["id"] != "msg_1" || page.NextCursor != "c2VxOjE=" {
		t.Fatalf("inbox page = %+v", page)
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != "mbx_1" || env.mail.lastLimit != 10 || env.mail.lastCursor != "abc" || !env.mail.lastUnread {
		t.Fatalf("inbox backend args = agent:%q mailbox:%q limit:%d cursor:%q unread:%v", env.mail.lastAgentID, env.mail.lastMailboxID, env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_1/messages", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list messages defaults = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastMailboxID != "mbx_1" || env.mail.lastLimit != 20 || env.mail.lastCursor != "" || env.mail.lastUnread {
		t.Fatalf("inbox defaults = mailbox:%q limit:%d cursor:%q unread:%v", env.mail.lastMailboxID, env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}

	for _, tc := range []struct {
		query string
		field string
	}{
		{"limit=0", "limit"},
		{"limit=51", "limit"},
		{"limit=abc", "limit"},
		{"unread_only=maybe", "unread_only"},
	} {
		rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_1/messages?"+tc.query, tokenValue, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("query %q = %d %s", tc.query, rec.Code, rec.Body.String())
		}
		if body := decodeRESTError(t, rec); body.Error.Code != "INVALID_ARGUMENT" || body.Error.Field != tc.field {
			t.Fatalf("query %q error = %+v", tc.query, body)
		}
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_1/messages/msg_1", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read message = %d %s", rec.Code, rec.Body.String())
	}
	var read struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	if read.Message["text_body"] != "code 123456" || read.Message["is_read"] != true {
		t.Fatalf("message = %v", read.Message)
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != "mbx_1" || env.mail.lastMessageID != "msg_1" {
		t.Fatalf("read backend args = agent:%q mailbox:%q message:%q", env.mail.lastAgentID, env.mail.lastMailboxID, env.mail.lastMessageID)
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST calls must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}

func TestMailRESTNotFoundDoesNotLeak(t *testing.T) {
	env := newTestEnv(t)
	tokenValue := env.accessToken(t, "mcp:mail.read")

	cases := []struct {
		err     error
		message string
	}{
		{apperror.NotFound("mailbox not found"), "mailbox not found"},
		{apperror.Forbidden("mailbox belongs to another agent"), "mailbox not found"},
		{apperror.InvalidArgumentField("invalid mailbox id", "mailbox_id"), "mailbox not found"},
	}
	for _, tc := range cases {
		env.mail.listErr = tc.err
		rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_other/messages", tokenValue, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("list %v = %d %s", tc.err, rec.Code, rec.Body.String())
		}
		body := decodeRESTError(t, rec)
		if body.Error.Code != "NOT_FOUND" || body.Error.Message != tc.message {
			t.Fatalf("list %v error = %+v", tc.err, body)
		}
		if strings.Contains(rec.Body.String(), "another agent") || strings.Contains(rec.Body.String(), "mbx_other") {
			t.Fatalf("404 body leaks existence: %s", rec.Body.String())
		}
	}

	env.mail.listErr = nil
	readCases := []struct {
		err     error
		message string
	}{
		{apperror.NotFound("message not found"), "message not found"},
		{apperror.Forbidden("message belongs to another agent"), "message not found"},
		{apperror.InvalidArgumentField("invalid mailbox id", "mailbox_id"), "message not found"},
	}
	for _, tc := range readCases {
		env.mail.readErr = tc.err
		rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/mailboxes/mbx_other/messages/msg_1", tokenValue, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("read %v = %d %s", tc.err, rec.Code, rec.Body.String())
		}
		body := decodeRESTError(t, rec)
		if body.Error.Code != "NOT_FOUND" || body.Error.Message != tc.message {
			t.Fatalf("read %v error = %+v", tc.err, body)
		}
		if strings.Contains(rec.Body.String(), "another agent") || strings.Contains(rec.Body.String(), "mbx_other") {
			t.Fatalf("404 body leaks existence: %s", rec.Body.String())
		}
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST calls must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}

func TestMailRESTIsRateLimitedPerAgent(t *testing.T) {
	env := newTestEnv(t, func(cfg *config.Config) {
		cfg.RateLimit = config.RateLimitConfig{RPS: 0.001, Burst: 1, MaxBuckets: 100}
	})
	tokenValue := env.accessToken(t, "mcp:mail.read")
	rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/quota", tokenValue, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("first quota = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/quota", tokenValue, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second quota = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response is missing Retry-After")
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "RATE_LIMITED" {
		t.Fatalf("rate limit error = %+v", body)
	}
}
