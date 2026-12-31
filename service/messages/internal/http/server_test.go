package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/response"
	msgsvc "github.com/wujunhui99/agents_im/service/messages/internal/http/msg/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func TestDomainRoutesRegisterNewPathsAndRequireGatewayIdentity(t *testing.T) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	handler, err := NewHandler(&msgsvc.ServiceContext{})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	// Every moved endpoint is served on its new domain path and fails closed
	// (401) when the edge gateway did not inject identity headers.
	newPaths := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/c/messages", `{"chatType":"single","clientMsgId":"c1","contentType":"text","content":"hi"}`},
		{http.MethodGet, "/c/messages/conversations/single:u1:u2/messages", ""},
		{http.MethodGet, "/c/messages/conversations/seqs", ""},
		{http.MethodPost, "/c/messages/conversations/single:u1:u2/read", `{"hasReadSeq":1}`},
		{http.MethodPost, "/c/messages/feedback", `{"category":"bug","title":"t","content":"c"}`},
		{http.MethodGet, "/c/messages/paired-agent", ""},
		{http.MethodGet, "/agent/messages/conversations/seqs", ""},
		{http.MethodGet, "/agent/messages/conversations/single:u1:u2/messages", ""},
		{http.MethodPost, "/agent/messages", `{"chatType":"single","clientMsgId":"c1","contentType":"text","content":"hi"}`},
		{http.MethodPost, "/agent/messages/conversations/single:u1:u2/read", `{"hasReadSeq":1}`},
	}
	for _, tc := range newPaths {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
		})
	}

	// Old api-gateway paths are not served by the domain listener.
	for _, oldPath := range []string{
		"/messages",
		"/conversations/seqs",
		"/conversations/single:u1:u2/messages",
		"/feedback",
		"/me/paired-agent",
		"/agent/conversations/seqs",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, oldPath, nil))
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("old path %s status = %d, want 404/405", oldPath, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
}
