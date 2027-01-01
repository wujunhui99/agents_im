package backend

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

const testOrgPublicID = "org_aaaaaaaaaaaaaaaaaaaaaa"

type recordedMailRequest struct {
	method string
	path   string
	query  string
	auth   string
	agent  string
	body   map[string]any
}

func TestMailHTTPBackendOrganizationSharingEndpoints(t *testing.T) {
	var requests []recordedMailRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record := recordedMailRequest{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), agent: r.Header.Get("X-Mail-Owner-ID"),
		}
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodDelete {
			_ = json.NewDecoder(r.Body).Decode(&record.body)
		}
		requests = append(requests, record)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/internal/mailboxes/mbx_1/organization":
			_, _ = w.Write([]byte(`{"mailbox":{"id":"mbx_1","address":"clink-test@agtim.io","prefix":"clink-test","domain":"agtim.io","is_primary":true,"org_id":"` + testOrgPublicID + `","status":"active","created_at":"2026-12-28T19:00:00Z"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/internal/mailboxes/mbx_1/organization":
			_, _ = w.Write([]byte(`{"mailbox":{"id":"mbx_1","address":"clink-test@agtim.io","prefix":"clink-test","domain":"agtim.io","is_primary":true,"status":"active","created_at":"2026-12-28T19:00:00Z"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/internal/organizations/"+testOrgPublicID+"/mailboxes":
			_, _ = w.Write([]byte(`{"mailboxes":[{"id":"mbx_1","address":"clink-test@agtim.io","prefix":"clink-test","domain":"agtim.io","is_primary":true,"org_id":"` + testOrgPublicID + `","status":"active","created_at":"2026-12-28T19:00:00Z"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages":
			_, _ = w.Write([]byte(`{"messages":[{"id":"msg_1","from":"digest@example.com","to":["clink-test@agtim.io"],"subject":"Shared","snippet":"preview","received_at":"2026-12-29T09:30:00Z","is_read":false,"has_attachments":false}],"next_cursor":"cursor_2"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages/msg_1":
			_, _ = w.Write([]byte(`{"message":{"id":"msg_1","from":"digest@example.com","to":["clink-test@agtim.io"],"cc":[],"subject":"Shared","text_body":"body","html_body":"","received_at":"2026-12-29T09:30:00Z","is_read":false,"attachments":[]}}`))
		case r.URL.Path == "/internal/organizations/"+testOrgPublicID+"/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","message":"not found"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "internal-secret", time.Second)
	ctx := context.Background()

	assigned, err := client.AssignMailboxOrganization(ctx, testMailAgentID, "mbx_1", testOrgPublicID)
	if err != nil {
		t.Fatalf("AssignMailboxOrganization: %v", err)
	}
	if assigned.OrgID != testOrgPublicID || assigned.Address != "clink-test@agtim.io" {
		t.Fatalf("assigned mailbox = %+v", assigned)
	}
	removed, err := client.RemoveMailboxOrganization(ctx, testMailAgentID, "mbx_1")
	if err != nil {
		t.Fatalf("RemoveMailboxOrganization: %v", err)
	}
	if removed.OrgID != "" || removed.ID != "mbx_1" {
		t.Fatalf("removed mailbox = %+v", removed)
	}
	mailboxes, err := client.ListOrganizationMailboxes(ctx, testOrgPublicID)
	if err != nil {
		t.Fatalf("ListOrganizationMailboxes: %v", err)
	}
	if len(mailboxes) != 1 || mailboxes[0].OrgID != testOrgPublicID {
		t.Fatalf("org mailboxes = %+v", mailboxes)
	}
	page, err := client.ListOrganizationInbox(ctx, testOrgPublicID, "mbx_1", 10, "cursor_1", true)
	if err != nil {
		t.Fatalf("ListOrganizationInbox: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Subject != "Shared" || page.NextCursor != "cursor_2" {
		t.Fatalf("org inbox page = %+v", page)
	}
	message, err := client.ReadOrganizationEmail(ctx, testOrgPublicID, "mbx_1", "msg_1")
	if err != nil {
		t.Fatalf("ReadOrganizationEmail: %v", err)
	}
	if message.TextBody != "body" || message.IsRead {
		t.Fatalf("org message = %+v", message)
	}

	if len(requests) != 5 {
		t.Fatalf("requests = %d, want 5", len(requests))
	}
	for _, request := range requests {
		if request.auth != "Bearer internal-secret" {
			t.Fatalf("%s %s authorization = %q", request.method, request.path, request.auth)
		}
	}
	if requests[0].method != http.MethodPut || requests[0].path != "/internal/mailboxes/mbx_1/organization" || requests[0].agent != testMailAgentID {
		t.Fatalf("assign request = %+v", requests[0])
	}
	if requests[0].body["org_id"] != testOrgPublicID {
		t.Fatalf("assign body = %+v", requests[0].body)
	}
	if requests[1].method != http.MethodDelete || requests[1].path != "/internal/mailboxes/mbx_1/organization" || requests[1].agent != testMailAgentID {
		t.Fatalf("remove request = %+v", requests[1])
	}
	if requests[2].method != http.MethodGet || requests[2].path != "/internal/organizations/"+testOrgPublicID+"/mailboxes" || requests[2].agent != "" {
		t.Fatalf("list org mailboxes request = %+v", requests[2])
	}
	if requests[3].path != "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages" || requests[3].agent != "" ||
		requests[3].query != "cursor=cursor_1&limit=10&unread_only=true" {
		t.Fatalf("org inbox request = %+v", requests[3])
	}
	if requests[4].path != "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages/msg_1" || requests[4].agent != "" {
		t.Fatalf("org read request = %+v", requests[4])
	}

	// Organization read errors still map to the closed apperror set.
	err = client.do(ctx, http.MethodGet, "/internal/organizations/"+testOrgPublicID+"/missing", nil, "", nil, nil)
	var appErr *apperror.Error
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeNotFound {
		t.Fatalf("org read 404 err = %v", err)
	}
}
