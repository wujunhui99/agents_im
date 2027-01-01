package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/admin/internal/httpapi"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// Admin auth failures must use the repository JSON envelope with a 401 so
// browser clients can distinguish them from ordinary bad-request errors.
func TestInstallHTTPErrorHandlerWritesJSONAuthFailure(t *testing.T) {
	installHTTPErrorHandler()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/c/admin/config/configmaps", nil)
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

// Malformed request bodies handled by admin go-zero handlers must return the
// 400 INVALID_ARGUMENT JSON envelope instead of go-zero's plain-text default.
func TestAdminMuxRendersParseErrorsAsJSONEnvelope(t *testing.T) {
	installHTTPErrorHandler()
	handler, err := httpapi.NewMux("admin", nil)
	if err != nil {
		t.Fatalf("build admin mux: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/c/admin/test-accounts", strings.NewReader(`{"email":`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var envelope response.Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body = %s", err, recorder.Body.String())
	}
	if envelope.Code != string(apperror.CodeInvalidArgument) {
		t.Fatalf("code = %q, want %q", envelope.Code, apperror.CodeInvalidArgument)
	}
	if envelope.Message != "invalid request: malformed JSON body" {
		t.Fatalf("message = %q", envelope.Message)
	}
}
