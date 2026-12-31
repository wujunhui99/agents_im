package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewRootHandlerDispatchesMailboxBFFAndInternalAPI(t *testing.T) {
	bff := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("bff:" + r.URL.Path))
	})
	internal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("internal:" + r.URL.Path))
	})
	root := newRootHandler(bff, internal)
	cases := []struct {
		path       string
		wantStatus int
		wantBody   string
	}{
		{"/c/mailbox", http.StatusCreated, "bff:/c/mailbox"},
		{"/c/mailbox/plans", http.StatusCreated, "bff:/c/mailbox/plans"},
		{"/c/mailbox/agents/agt_agent/mailboxes/mbx_1/messages", http.StatusCreated, "bff:/c/mailbox/agents/agt_agent/mailboxes/mbx_1/messages"},
		{"/c/mailboxx/plans", http.StatusAccepted, "internal:/c/mailboxx/plans"},
		{"/healthz", http.StatusAccepted, "internal:/healthz"},
		{"/readyz", http.StatusAccepted, "internal:/readyz"},
		{"/internal/inbound", http.StatusAccepted, "internal:/internal/inbound"},
		{"/internal/inbox", http.StatusAccepted, "internal:/internal/inbox"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			root.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			if recorder.Body.String() != tc.wantBody {
				t.Fatalf("body = %q, want %q", recorder.Body.String(), tc.wantBody)
			}
		})
	}
}
