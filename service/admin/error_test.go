package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	adminsvc "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/httpapi"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc"
)

type errorTestAdminRPC struct {
	adminclient.Admin
}

func (errorTestAdminRPC) GetUserDetail(_ context.Context, in *adminpb.UserDetailRequest, _ ...grpc.CallOption) (*adminpb.UserDetailResponse, error) {
	return &adminpb.UserDetailResponse{User: &adminpb.AdminUser{AccountId: in.GetAccountId(), AccountType: "admin"}}, nil
}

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
	handler, err := httpapi.NewMux("admin", &adminsvc.ServiceContext{AdminRPC: errorTestAdminRPC{}})
	if err != nil {
		t.Fatalf("build admin mux: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/c/admin/test-accounts", strings.NewReader(`{"email":`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Agents-User-Id", "admin-1")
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
