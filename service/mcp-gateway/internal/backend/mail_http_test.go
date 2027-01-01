package backend

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

const testMailAgentID = "agt_AAAAAAAAAAAAAAAAAAAAAA"

func TestMailHTTPBackendClaimAndMailboxEndpoints(t *testing.T) {
	var gotAuth, gotAgent, gotClaimDomain string
	claimCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAgent = r.Header.Get("X-Mail-Owner-ID")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/mailboxes/claim":
			claimCalls++
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("claim request = %s %s", r.Method, r.Header.Get("Content-Type"))
			}
			var in struct {
				Prefix string `json:"prefix"`
				Domain string `json:"domain"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Prefix != "clink-test" {
				t.Errorf("prefix = %q", in.Prefix)
			}
			gotClaimDomain = in.Domain
			domain := "agtim.io"
			if in.Domain != "" {
				domain = in.Domain
			}
			response := map[string]any{
				"mailbox": map[string]any{
					"id": "mbx_1", "address": "clink-test@" + domain, "prefix": "clink-test", "domain": domain,
					"is_primary": claimCalls == 1, "status": "active", "created_at": "2026-12-28T19:00:00Z",
				},
				"quota": map[string]any{
					"base_quantity": 2, "purchased_quantity": 0, "used_quantity": 1, "available_quantity": 1,
					"claim_capacity": 2, "service_capacity": 2, "over_quota": 0, "grants": nil,
				},
			}
			_ = json.NewEncoder(w).Encode(response)
		case "/internal/mailboxes":
			_, _ = w.Write([]byte(`{"mailboxes":[{"id":"mbx_1","address":"clink-test@agtim.io","prefix":"clink-test","domain":"agtim.io","is_primary":true,"status":"active","created_at":"2026-12-28T19:00:00Z"},{"id":"mbx_2","address":"clink-ops@agtim.io","prefix":"clink-ops","domain":"agtim.io","is_primary":false,"status":"read_only","created_at":"2026-12-29T10:00:00Z"}],"quota":{"base_quantity":3,"purchased_quantity":20,"used_quantity":2,"available_quantity":21,"claim_capacity":3,"service_capacity":23,"over_quota":0,"grants":null}}`))
		case "/internal/domains":
			_, _ = w.Write([]byte(`{"domains":["agtim.io","agenticim.xyz","agtrsi.xyz"],"default_domain":"agtim.io"}`))
		case "/internal/mailbox":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","message":"mailbox not claimed"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "internal-secret", time.Second)
	ctx := context.Background()
	claimed, err := client.ClaimMailbox(ctx, testMailAgentID, ClaimMailboxInput{Prefix: "clink-test"})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if claimed.Mailbox.ID != "mbx_1" || claimed.Mailbox.Address != "clink-test@agtim.io" || !claimed.Mailbox.IsPrimary || claimed.Mailbox.Status != "active" {
		t.Fatalf("mailbox = %+v", claimed.Mailbox)
	}
	if claimed.Quota.BaseQuantity != 2 || claimed.Quota.AvailableQuantity != 1 || claimed.Quota.Grants == nil {
		t.Fatalf("quota = %+v", claimed.Quota)
	}
	if gotAuth != "Bearer internal-secret" || gotAgent != testMailAgentID {
		t.Fatalf("headers auth=%q agent=%q", gotAuth, gotAgent)
	}
	if gotClaimDomain != "" {
		t.Fatalf("omitted domain = %q, want empty", gotClaimDomain)
	}

	claimed, err = client.ClaimMailbox(ctx, testMailAgentID, ClaimMailboxInput{Prefix: "clink-test", Domain: "custom.example"})
	if err != nil {
		t.Fatalf("claim with domain: %v", err)
	}
	if gotClaimDomain != "custom.example" {
		t.Fatalf("claim domain = %q", gotClaimDomain)
	}
	if claimed.Mailbox.Domain != "custom.example" || claimed.Mailbox.Address != "clink-test@custom.example" {
		t.Fatalf("claimed mailbox = %+v", claimed.Mailbox)
	}

	_, err = client.GetMailbox(ctx, testMailAgentID, "")
	var appErr *apperror.Error
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeNotFound {
		t.Fatalf("get primary missing mailbox err = %v (gotAuth=%q gotAgent=%q)", err, gotAuth, gotAgent)
	}

	mailbox, err := client.GetMailbox(ctx, testMailAgentID, "mbx_2")
	if err != nil {
		t.Fatalf("get mailbox by id: %v", err)
	}
	if mailbox.Address != "clink-ops@agtim.io" || mailbox.Status != "read_only" || mailbox.IsPrimary {
		t.Fatalf("mailbox by id = %+v", mailbox)
	}

	_, err = client.GetMailbox(ctx, testMailAgentID, "mbx_missing")
	appErr = nil
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeNotFound || appErr.Field != "mailbox_id" {
		t.Fatalf("get unknown mailbox err = %v", err)
	}

	list, err := client.ListMailboxes(ctx, testMailAgentID)
	if err != nil {
		t.Fatalf("list mailboxes: %v", err)
	}
	if len(list.Mailboxes) != 2 || list.Mailboxes[1].ID != "mbx_2" {
		t.Fatalf("mailboxes = %+v", list.Mailboxes)
	}
	if list.Quota.BaseQuantity != 3 || list.Quota.ServiceCapacity != 23 || list.Quota.Grants == nil {
		t.Fatalf("list quota = %+v", list.Quota)
	}

	domains, err := client.ListDomains(ctx, testMailAgentID)
	if err != nil {
		t.Fatalf("list domains: %v", err)
	}
	if len(domains.Domains) != 3 || domains.Domains[1] != "agenticim.xyz" || domains.Domains[2] != "agtrsi.xyz" ||
		domains.DefaultDomain != "agtim.io" {
		t.Fatalf("domains = %+v", domains)
	}
}

func TestMailHTTPBackendListInboxQuery(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/inbox" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("X-Mail-Owner-ID") != testMailAgentID {
			t.Errorf("headers = auth:%q agent:%q", r.Header.Get("Authorization"), r.Header.Get("X-Mail-Owner-ID"))
		}
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"messages":[{"id":"msg_2","from":"a@example.com","to":null,"subject":"hi","snippet":"hello","received_at":"2026-12-28T19:02:00Z","is_read":false}],"next_cursor":"c2VxOjE="}`))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	page, err := client.ListInbox(context.Background(), testMailAgentID, "mbx_2", 20, "c2VxOjI=", true)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{"mailbox_id=mbx_2", "limit=20", "unread_only=true", "cursor=c2VxOjI%3D"} {
		if !strings.Contains(gotQuery, want) {
			t.Fatalf("query %q missing %q", gotQuery, want)
		}
	}
	if len(page.Messages) != 1 || page.Messages[0].To == nil || page.NextCursor != "c2VxOjE=" {
		t.Fatalf("page = %+v", page)
	}

	// An omitted mailbox_id must not be sent; the mailbox service picks primary.
	_, err = client.ListInbox(context.Background(), testMailAgentID, "", 20, "", false)
	if err != nil {
		t.Fatalf("list default: %v", err)
	}
	if strings.Contains(gotQuery, "mailbox_id=") || strings.Contains(gotQuery, "unread_only") || strings.Contains(gotQuery, "cursor=") {
		t.Fatalf("default query = %q, want only limit", gotQuery)
	}
}

func TestMailHTTPBackendReadEmailQueryAndQuota(t *testing.T) {
	var messageQuery, quotaAuth, quotaAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/messages/msg_1":
			messageQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"message":{"id":"msg_1","from":"noreply@clink.ai","to":["clink-test@agtim.io"],"cc":null,"subject":"Clink OTP","text_body":"code 123456","html_body":"","received_at":"2026-12-28T19:01:00Z","is_read":true,"attachments":null}}`))
		case "/internal/quota":
			quotaAuth = r.Header.Get("Authorization")
			quotaAgent = r.Header.Get("X-Mail-Owner-ID")
			_, _ = w.Write([]byte(`{"quota":{"base_quantity":2,"purchased_quantity":0,"used_quantity":1,"available_quantity":1,"claim_capacity":2,"service_capacity":2,"over_quota":0,"grants":null}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	ctx := context.Background()
	message, err := client.ReadEmail(ctx, testMailAgentID, "mbx_2", "msg_1")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if message.Subject != "Clink OTP" || !message.IsRead {
		t.Fatalf("message = %+v", message)
	}
	if message.Attachments == nil || message.CC == nil {
		t.Fatalf("empty arrays must be normalized, got %+v", message)
	}
	if messageQuery != "mailbox_id=mbx_2" {
		t.Fatalf("message query = %q, want mailbox_id=mbx_2", messageQuery)
	}

	_, err = client.ReadEmail(ctx, testMailAgentID, "", "msg_1")
	if err != nil {
		t.Fatalf("read primary: %v", err)
	}
	if messageQuery != "" {
		t.Fatalf("primary message query = %q, want empty", messageQuery)
	}

	quota, err := client.GetQuota(ctx, testMailAgentID)
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	if quota.BaseQuantity != 2 || quota.AvailableQuantity != 1 || quota.Grants == nil {
		t.Fatalf("quota = %+v", quota)
	}
	if quotaAuth != "Bearer token" || quotaAgent != testMailAgentID {
		t.Fatalf("quota headers auth=%q agent=%q", quotaAuth, quotaAgent)
	}
}

func TestMailHTTPBackendMapsDomainErrors(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantCode    apperror.Code
		wantMessage string
		wantField   string
	}{
		{
			name:        "already exists",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"ALREADY_EXISTS","message":"prefix already taken","field":"prefix"}}`,
			wantCode:    apperror.CodeAlreadyExists,
			wantMessage: "prefix already taken",
			wantField:   "prefix",
		},
		{
			name:        "quota exceeded",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"QUOTA_EXCEEDED","message":"mailbox capacity exhausted","field":"prefix"}}`,
			wantCode:    CodeQuotaExceeded,
			wantMessage: "mailbox capacity exhausted",
			wantField:   "prefix",
		},
		{
			name:        "quota exceeded default message",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"QUOTA_EXCEEDED"}}`,
			wantCode:    CodeQuotaExceeded,
			wantMessage: "mailbox quota exceeded",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := NewMailHTTPBackend(server.URL, "token", time.Second)
			_, err := client.ClaimMailbox(context.Background(), testMailAgentID, ClaimMailboxInput{Prefix: "clink-test"})
			var appErr *apperror.Error
			if !errors.As(err, &appErr) {
				t.Fatalf("err = %v", err)
			}
			if appErr.Code != tc.wantCode || appErr.Message != tc.wantMessage || appErr.Field != tc.wantField {
				t.Fatalf("app error = %+v, want code=%s message=%q field=%q", appErr, tc.wantCode, tc.wantMessage, tc.wantField)
			}
		})
	}
}

func TestMailHTTPBackendRejectsMalformedSuccessBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	_, err := client.GetMailbox(context.Background(), testMailAgentID, "")
	var appErr *apperror.Error
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeInternal {
		t.Fatalf("err = %v", err)
	}
}

func TestMailHTTPBackendSendsHumanSubjectAsMailOwnerHeader(t *testing.T) {
	var gotOwner, gotLegacyAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOwner = r.Header.Get("X-Mail-Owner-ID")
		gotLegacyAgent = r.Header.Get("X-Agent-ID")
		_, _ = w.Write([]byte(`{"mailboxes":[],"quota":{"base_quantity":0,"grants":[]}}`))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	if _, err := client.ListMailboxes(context.Background(), "hum_BBBBBBBBBBBBBBBBBBBBBB"); err != nil {
		t.Fatalf("list mailboxes: %v", err)
	}
	if gotOwner != "hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("X-Mail-Owner-ID = %q, want human subject", gotOwner)
	}
	if gotLegacyAgent != "" {
		t.Fatalf("legacy X-Agent-ID must not be sent: %q", gotLegacyAgent)
	}
}
