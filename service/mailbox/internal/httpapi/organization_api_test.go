package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const testOrgID = "org_aaaaaaaaaaaaaaaaaaaaaa"

func internalOnlyRequest(method, target string, body *strings.Reader) *http.Request {
	var reader *strings.Reader
	if body != nil {
		reader = body
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	return req
}

func TestOrganizationRoutesAuthentication(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	// Organization read routes accept the internal bearer token without an
	// owning Agent header; missing bearer is still rejected.
	noAuth := perform(handler, httptest.NewRequest(http.MethodGet, "/internal/organizations/"+testOrgID+"/mailboxes", nil))
	if noAuth.Code != http.StatusUnauthorized {
		t.Fatalf("org route without bearer = %d %s", noAuth.Code, noAuth.Body.String())
	}
	rec := perform(handler, internalOnlyRequest(http.MethodGet, "/internal/organizations/"+testOrgID+"/mailboxes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("org route with internal bearer = %d %s", rec.Code, rec.Body.String())
	}
	if app.listOrgMailboxesCalls != 1 || app.lastOrgID != testOrgID {
		t.Fatalf("org route app call = %d org=%q", app.listOrgMailboxesCalls, app.lastOrgID)
	}

	// Owner assign/remove still require X-Mail-Owner-ID in addition to the token.
	body := strings.NewReader(`{"org_id":"` + testOrgID + `"}`)
	noAgent := perform(handler, internalOnlyRequest(http.MethodPut, "/internal/mailboxes/"+testMailboxID.String()+"/organization", body))
	if noAgent.Code != http.StatusUnauthorized {
		t.Fatalf("assign without X-Mail-Owner-ID = %d %s", noAgent.Code, noAgent.Body.String())
	}
	if app.assignOrgCalls != 0 {
		t.Fatalf("unauthenticated assign reached app %d time(s)", app.assignOrgCalls)
	}
}

func TestOrganizationMailboxRoutesMapRequestAndResponse(t *testing.T) {
	app := &stubApp{
		assignOrgFn: func(_ context.Context, agentID, rawMailboxID, rawOrgID string) (service.Mailbox, error) {
			return service.Mailbox{
				ID: testMailboxID, OwnerAccountID: agentID, Address: "clink-test@agtim.xyz",
				Prefix: "clink-test", Domain: "agtim.xyz", IsPrimary: true, OrgID: rawOrgID,
				Status: service.MailboxStatusActive, CreatedAt: testHTTPNow,
			}, nil
		},
		listOrgMailboxesFn: func(context.Context, string) ([]service.Mailbox, error) {
			return []service.Mailbox{{
				ID: testMailboxID, OwnerAccountID: testAgentID, Address: "clink-test@agtim.xyz",
				Prefix: "clink-test", Domain: "agtim.xyz", IsPrimary: true, OrgID: testOrgID,
				Status: service.MailboxStatusActive, CreatedAt: testHTTPNow,
			}}, nil
		},
		listOrgInboxFn: func(_ context.Context, rawOrgID, rawMailboxID string, query service.InboxQuery) (service.InboxPage, error) {
			if rawOrgID != testOrgID || rawMailboxID != testMailboxID.String() || query.Limit != "10" || query.Cursor != "cursor_2" || query.UnreadOnly != "true" {
				t.Fatalf("org inbox query mapping = org:%q mailbox:%q query:%+v", rawOrgID, rawMailboxID, query)
			}
			return service.InboxPage{Messages: []service.InboxMessage{{
				ID: testMailboxID, FromAddress: "sender@example.com", To: []string{"clink-test@agtim.xyz"},
				Subject: "hello", Snippet: "preview", ReceivedAt: testHTTPNow, HasAttachments: true,
			}}, NextCursor: "cursor_3"}, nil
		},
		getOrgMessageFn: func(_ context.Context, rawOrgID, rawMailboxID, rawMessageID string) (service.Message, error) {
			if rawOrgID != testOrgID || rawMailboxID != testMailboxID.String() || rawMessageID != "msg_test" {
				t.Fatalf("org message mapping = org:%q mailbox:%q message:%q", rawOrgID, rawMailboxID, rawMessageID)
			}
			return service.Message{
				ID: testMailboxID, FromAddress: "sender@example.com", To: []string{"clink-test@agtim.xyz"},
				Cc: []string{"cc@example.com"}, Subject: "hello", TextBody: "body", ReceivedAt: testHTTPNow,
				Attachments: []service.Attachment{{Filename: "a.pdf", ContentType: "application/pdf", Size: 12}},
			}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()

	assignBody := strings.NewReader(`{"org_id":"` + testOrgID + `"}`)
	assign := perform(handler, authedRequest(http.MethodPut, "/internal/mailboxes/"+testMailboxID.String()+"/organization", assignBody))
	if assign.Code != http.StatusOK {
		t.Fatalf("assign = %d %s", assign.Code, assign.Body.String())
	}
	if app.lastAgentID != testAgentID || app.lastMailboxID != testMailboxID.String() || app.lastOrgID != testOrgID {
		t.Fatalf("assign args = agent:%q mailbox:%q org:%q", app.lastAgentID, app.lastMailboxID, app.lastOrgID)
	}
	var assigned struct {
		Mailbox mailboxResponse `json:"mailbox"`
	}
	if err := json.Unmarshal(assign.Body.Bytes(), &assigned); err != nil {
		t.Fatalf("decode assign: %v", err)
	}
	if assigned.Mailbox.OrgID != testOrgID || assigned.Mailbox.Address != "clink-test@agtim.xyz" {
		t.Fatalf("assign response = %#v", assigned.Mailbox)
	}

	remove := perform(handler, authedRequest(http.MethodDelete, "/internal/mailboxes/"+testMailboxID.String()+"/organization", nil))
	if remove.Code != http.StatusOK || app.removeOrgCalls != 1 || app.lastMailboxID != testMailboxID.String() {
		t.Fatalf("remove = %d calls=%d mailbox=%q body=%s", remove.Code, app.removeOrgCalls, app.lastMailboxID, remove.Body.String())
	}

	list := perform(handler, internalOnlyRequest(http.MethodGet, "/internal/organizations/"+testOrgID+"/mailboxes", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list org mailboxes = %d %s", list.Code, list.Body.String())
	}
	var listed struct {
		Mailboxes []mailboxResponse `json:"mailboxes"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed.Mailboxes) != 1 || listed.Mailboxes[0].OrgID != testOrgID {
		t.Fatalf("list org mailboxes = %#v, %v", listed, err)
	}

	inbox := perform(handler, internalOnlyRequest(http.MethodGet, "/internal/organizations/"+testOrgID+"/mailboxes/"+testMailboxID.String()+"/messages?limit=10&cursor=cursor_2&unread_only=true", nil))
	if inbox.Code != http.StatusOK {
		t.Fatalf("org inbox = %d %s", inbox.Code, inbox.Body.String())
	}
	var page inboxResponse
	if err := json.Unmarshal(inbox.Body.Bytes(), &page); err != nil || len(page.Messages) != 1 || page.Messages[0].Subject != "hello" || page.NextCursor != "cursor_3" {
		t.Fatalf("org inbox response = %#v, %v", page, err)
	}

	read := perform(handler, internalOnlyRequest(http.MethodGet, "/internal/organizations/"+testOrgID+"/mailboxes/"+testMailboxID.String()+"/messages/msg_test", nil))
	if read.Code != http.StatusOK {
		t.Fatalf("org message = %d %s", read.Code, read.Body.String())
	}
	var message struct {
		Message messageResponse `json:"message"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &message); err != nil || message.Message.Subject != "hello" || len(message.Message.Attachments) != 1 {
		t.Fatalf("org message response = %#v, %v", message, err)
	}

	// Domain errors keep their status and field.
	app.assignOrgFn = func(context.Context, string, string, string) (service.Mailbox, error) {
		return service.Mailbox{}, &service.Error{Code: service.CodeInvalidArgument, Message: "invalid organization id", Field: "org_id"}
	}
	bad := perform(handler, authedRequest(http.MethodPut, "/internal/mailboxes/"+testMailboxID.String()+"/organization", strings.NewReader(`{"org_id":"bad"}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad assign = %d %s", bad.Code, bad.Body.String())
	}
	envelope := decodeErrorEnvelope(t, bad)
	if envelope.Error.Code != "INVALID_ARGUMENT" || envelope.Error.Field != "org_id" {
		t.Fatalf("bad assign error = %#v", envelope)
	}
}
