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
	testAgentID       = "agt_test_agent"
)

var testHTTPNow = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

type stubApp struct {
	claimFn      func(ctx context.Context, agentID, prefix string) (service.Mailbox, error)
	getMailboxFn func(ctx context.Context, agentID string) (service.Mailbox, error)
	listInboxFn  func(ctx context.Context, agentID string, query service.InboxQuery) (service.InboxPage, error)
	getMessageFn func(ctx context.Context, agentID, rawID string) (service.Message, error)
	inboundFn    func(ctx context.Context, raw []byte) (service.InboundResult, error)

	claimCalls      int
	getMailboxCalls int
	listInboxCalls  int
	getMessageCalls int
	inboundCalls    int

	lastAgentID    string
	lastPrefix     string
	lastQuery      service.InboxQuery
	lastMessageID  string
	lastInboundRaw []byte
}

func (s *stubApp) Claim(ctx context.Context, agentID, prefix string) (service.Mailbox, error) {
	s.claimCalls++
	s.lastAgentID = agentID
	s.lastPrefix = prefix
	if s.claimFn != nil {
		return s.claimFn(ctx, agentID, prefix)
	}
	return service.Mailbox{}, nil
}

func (s *stubApp) GetMailbox(ctx context.Context, agentID string) (service.Mailbox, error) {
	s.getMailboxCalls++
	s.lastAgentID = agentID
	if s.getMailboxFn != nil {
		return s.getMailboxFn(ctx, agentID)
	}
	return service.Mailbox{}, nil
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

func (s *stubApp) GetMessage(ctx context.Context, agentID, rawID string) (service.Message, error) {
	s.getMessageCalls++
	s.lastAgentID = agentID
	s.lastMessageID = rawID
	if s.getMessageFn != nil {
		return s.getMessageFn(ctx, agentID, rawID)
	}
	return service.Message{}, nil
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
	req.Header.Set("X-Agent-ID", testAgentID)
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
		getMailboxFn: func(context.Context, string) (service.Mailbox, error) {
			return service.Mailbox{
				Address:   "clink-test@agtim.xyz",
				Prefix:    "clink-test",
				Domain:    "agtim.xyz",
				CreatedAt: testHTTPNow,
			}, nil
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
		{name: "missing agent", auth: "Bearer " + testInternalToken},
		{name: "malformed agent", auth: "Bearer " + testInternalToken, agent: "hum_not-an-agent"},
		{name: "invalid agent characters", auth: "Bearer " + testInternalToken, agent: "agt_bad agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/internal/mailbox", nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.agent != "" {
				req.Header.Set("X-Agent-ID", tc.agent)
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
		getMailboxFn: func(context.Context, string) (service.Mailbox, error) {
			return service.Mailbox{}, &service.Error{Code: service.CodeNotFound, Message: "mailbox not claimed"}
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
		getMailboxFn: func(context.Context, string) (service.Mailbox, error) {
			return service.Mailbox{}, errors.New("secret-internal-detail from storage")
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

func TestClaimSuccessAndRequestValidation(t *testing.T) {
	app := &stubApp{
		claimFn: func(_ context.Context, agentID, prefix string) (service.Mailbox, error) {
			return service.Mailbox{
				AgentID:   agentID,
				Address:   prefix + "@agtim.xyz",
				Prefix:    prefix,
				Domain:    "agtim.xyz",
				CreatedAt: testHTTPNow,
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()

	recorder := perform(handler, authedRequest(http.MethodPost, "/internal/mailboxes/claim", strings.NewReader(`{"prefix":"clink-test"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("claim status = %d %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Mailbox struct {
			Address   string `json:"address"`
			Prefix    string `json:"prefix"`
			Domain    string `json:"domain"`
			CreatedAt string `json:"created_at"`
		} `json:"mailbox"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode claim response: %v", err)
	}
	if response.Mailbox.Address != "clink-test@agtim.xyz" || response.Mailbox.Prefix != "clink-test" ||
		response.Mailbox.Domain != "agtim.xyz" || response.Mailbox.CreatedAt != "2026-01-02T03:04:05.123456789Z" {
		t.Fatalf("claim response = %#v", response.Mailbox)
	}
	if app.claimCalls != 1 || app.lastAgentID != testAgentID || app.lastPrefix != "clink-test" {
		t.Fatalf("claim call = %d agent=%q prefix=%q", app.claimCalls, app.lastAgentID, app.lastPrefix)
	}

	invalidBodies := []string{
		"",
		"{",
		`{"prefix":123}`,
		`{"prefix":"a"} {"prefix":"b"}`,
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
	if app.claimCalls != 1 {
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
	if app.claimCalls != 1 {
		t.Fatalf("oversized JSON reached the application (%d calls)", app.claimCalls)
	}
}

func TestInboxQueryMappingAndResponse(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()
	readAt := testHTTPNow.Add(time.Minute)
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
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/inbox?limit=7&cursor=opaque-current&unread_only=true", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("inbox status = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.lastQuery != (service.InboxQuery{Limit: "7", Cursor: "opaque-current", UnreadOnly: "true"}) {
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
	readAt := testHTTPNow
	app := &stubApp{
		getMessageFn: func(context.Context, string, string) (service.Message, error) {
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
	recorder := perform(handler, authedRequest(http.MethodGet, "/internal/messages/"+rawID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("message status = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.lastMessageID != rawID {
		t.Fatalf("path id passed to service = %q, want %q", app.lastMessageID, rawID)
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

	// Nil slices in the domain object must still serialize as empty JSON arrays,
	// and an unread row must report is_read=false.
	app.getMessageFn = func(context.Context, string, string) (service.Message, error) {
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
		getMessageFn: func(context.Context, string, string) (service.Message, error) {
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
		claimFn: func(context.Context, string, string) (service.Mailbox, error) {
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
