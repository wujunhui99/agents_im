package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// Gateway auth failures must use the repository JSON envelope with a 401 so
// browser clients can distinguish them from ordinary bad-request errors.
func TestInstallHTTPErrorHandlerWritesJSONAuthFailure(t *testing.T) {
	installHTTPErrorHandler()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/c/mailbox/summary", nil)
	httpx.ErrorCtx(request.Context(), recorder, apperror.Unauthenticated("token session is not active"))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body = %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var envelope response.Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body = %s", err, recorder.Body.String())
	}
	if envelope.Code != string(apperror.CodeUnauthenticated) {
		t.Fatalf("code = %q, want %q", envelope.Code, apperror.CodeUnauthenticated)
	}
	if envelope.Message != "token session is not active" {
		t.Fatalf("message = %q", envelope.Message)
	}
}
