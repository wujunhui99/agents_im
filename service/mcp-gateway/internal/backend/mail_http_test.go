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

func TestMailHTTPBackendClaimAndRead(t *testing.T) {
	var gotAuth, gotAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAgent = r.Header.Get("X-Agent-ID")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/mailboxes/claim":
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("claim request = %s %s", r.Method, r.Header.Get("Content-Type"))
			}
			var in struct {
				Prefix string `json:"prefix"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Prefix != "clink-test" {
				t.Errorf("prefix = %q", in.Prefix)
			}
			_, _ = w.Write([]byte(`{"mailbox":{"address":"clink-test@agtim.xyz","prefix":"clink-test","domain":"agtim.xyz","created_at":"2026-12-28T19:00:00Z"}}`))
		case "/internal/messages/msg_1":
			_, _ = w.Write([]byte(`{"message":{"id":"msg_1","from":"noreply@clink.ai","to":["clink-test@agtim.xyz"],"cc":null,"subject":"Clink OTP","text_body":"code 123456","html_body":"","received_at":"2026-12-28T19:01:00Z","is_read":true,"attachments":null}}`))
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
	mailbox, err := client.ClaimMailbox(ctx, "agt_AAAAAAAAAAAAAAAAAAAAAA", "clink-test")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if mailbox.Address != "clink-test@agtim.xyz" || mailbox.Domain != "agtim.xyz" {
		t.Fatalf("mailbox = %+v", mailbox)
	}
	if gotAuth != "Bearer internal-secret" || gotAgent != "agt_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("headers auth=%q agent=%q", gotAuth, gotAgent)
	}

	message, err := client.ReadEmail(ctx, "agt_AAAAAAAAAAAAAAAAAAAAAA", "msg_1")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if message.Subject != "Clink OTP" || !message.IsRead {
		t.Fatalf("message = %+v", message)
	}
	if message.Attachments == nil || message.CC == nil {
		t.Fatalf("empty arrays must be normalized, got %+v", message)
	}

	_, err = client.GetMailbox(ctx, "agt_AAAAAAAAAAAAAAAAAAAAAA")
	var appErr *apperror.Error
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeNotFound {
		t.Fatalf("get missing mailbox err = %v", err)
	}
}

func TestMailHTTPBackendListInboxQuery(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/inbox" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"messages":[{"id":"msg_2","from":"a@example.com","to":null,"subject":"hi","snippet":"hello","received_at":"2026-12-28T19:02:00Z","is_read":false}],"next_cursor":"c2VxOjE="}`))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	page, err := client.ListInbox(context.Background(), "agt_AAAAAAAAAAAAAAAAAAAAAA", 20, "c2VxOjI=", true)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(gotQuery, "limit=20") || !strings.Contains(gotQuery, "unread_only=true") || !strings.Contains(gotQuery, "cursor=c2VxOjI%3D") {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(page.Messages) != 1 || page.Messages[0].To == nil || page.NextCursor != "c2VxOjE=" {
		t.Fatalf("page = %+v", page)
	}
}

func TestMailHTTPBackendMapsDomainErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"ALREADY_EXISTS","message":"prefix already taken","field":"prefix"}}`))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	_, err := client.ClaimMailbox(context.Background(), "agt_AAAAAAAAAAAAAAAAAAAAAA", "clink-test")
	var appErr *apperror.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("err = %v", err)
	}
	if appErr.Code != apperror.CodeAlreadyExists || appErr.Message != "prefix already taken" || appErr.Field != "prefix" {
		t.Fatalf("app error = %+v", appErr)
	}
}

func TestMailHTTPBackendRejectsMalformedSuccessBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer server.Close()

	client := NewMailHTTPBackend(server.URL, "token", time.Second)
	_, err := client.GetMailbox(context.Background(), "agt_AAAAAAAAAAAAAAAAAAAAAA")
	var appErr *apperror.Error
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeInternal {
		t.Fatalf("err = %v", err)
	}
}
