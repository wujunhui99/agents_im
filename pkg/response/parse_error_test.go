package response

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
	"github.com/zeromicro/go-zero/rest/httpx"
)

type parseProbeRequest struct {
	Name  string    `json:"name"`
	Count int64     `json:"count,optional"`
	Limit int64     `form:"limit,optional"`
	When  time.Time `json:"when,optional"`
}

func TestGoZeroErrorHandlerCtxClassifiesHTTPXParseErrors(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
		wantMessage string
	}{
		{
			name:        "malformed JSON truncated body",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{"name":`,
			wantMessage: "invalid request: malformed JSON body",
		},
		{
			name:        "malformed JSON syntax",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{bad}`,
			wantMessage: "invalid request: malformed JSON body",
		},
		{
			name:        "wrong field type number for string",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{"name":123}`,
			wantMessage: `invalid request: field "name" has an invalid type`,
		},
		{
			name:        "wrong field type string for int",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{"name":"a","count":"abc"}`,
			wantMessage: `invalid request: field "count" has an invalid type`,
		},
		{
			name:        "missing required field",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{}`,
			wantMessage: `invalid request: field "name" is required`,
		},
		{
			name:        "null required field",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{"name":null}`,
			wantMessage: `invalid request: field "name" is invalid`,
		},
		{
			name:        "non-object JSON body",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `[]`,
			wantMessage: "invalid request: request body has an invalid type",
		},
		{
			name:        "invalid query integer",
			method:      http.MethodGet,
			path:        "/c/test?limit=abc",
			wantMessage: "invalid request: invalid parameter value",
		},
		{
			name:        "invalid JSON time",
			method:      http.MethodPost,
			path:        "/c/test",
			contentType: "application/json",
			body:        `{"name":"a","when":"notatime"}`,
			wantMessage: "invalid request: invalid time value",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.contentType != "" {
				request.Header.Set("Content-Type", tc.contentType)
			}
			var parsed parseProbeRequest
			parseErr := httpx.Parse(request, &parsed)
			if parseErr == nil {
				t.Fatal("httpx.Parse returned nil error")
			}

			status, payload := GoZeroErrorHandlerCtx(context.Background(), parseErr)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; err = %v", status, parseErr)
			}
			envelope, ok := payload.(Envelope)
			if !ok {
				t.Fatalf("payload type = %T", payload)
			}
			if envelope.Code != string(apperror.CodeInvalidArgument) {
				t.Fatalf("code = %q, want %q", envelope.Code, apperror.CodeInvalidArgument)
			}
			if envelope.Message != tc.wantMessage {
				t.Fatalf("message = %q, want %q", envelope.Message, tc.wantMessage)
			}
		})
	}
}

func TestGoZeroErrorHandlerCtxKeepsInternalErrorsAs500(t *testing.T) {
	internalErr := errors.New("database connection refused: password=secret")
	status, payload := GoZeroErrorHandlerCtx(context.Background(), internalErr)
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", status)
	}
	envelope, ok := payload.(Envelope)
	if !ok {
		t.Fatalf("payload type = %T", payload)
	}
	if envelope.Code != string(apperror.CodeInternal) {
		t.Fatalf("code = %q, want %q", envelope.Code, apperror.CodeInternal)
	}
	if envelope.Message != "internal server error" {
		t.Fatalf("message = %q, want generic internal message", envelope.Message)
	}
	if strings.Contains(envelope.Message, "database") || strings.Contains(envelope.Message, "secret") {
		t.Fatalf("internal error detail leaked: %q", envelope.Message)
	}
}

func TestGoZeroErrorHandlerCtxPreservesAppErrorSemantics(t *testing.T) {
	status, payload := GoZeroErrorHandlerCtx(context.Background(), apperror.NotFound("widget not found"))
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
	envelope, ok := payload.(Envelope)
	if !ok {
		t.Fatalf("payload type = %T", payload)
	}
	if envelope.Code != string(apperror.CodeNotFound) || envelope.Message != "widget not found" {
		t.Fatalf("envelope = %+v", envelope)
	}
}

func TestHTTPXErrorCtxRendersParseErrorAsJSONEnvelope(t *testing.T) {
	httpx.SetErrorHandlerCtx(GoZeroErrorHandlerCtx)
	t.Cleanup(func() { httpx.SetErrorHandlerCtx(nil) })

	request := httptest.NewRequest(http.MethodPost, "/c/test", strings.NewReader(`{"name":`))
	request.Header.Set("Content-Type", "application/json")
	var parsed parseProbeRequest
	parseErr := httpx.Parse(request, &parsed)
	if parseErr == nil {
		t.Fatal("httpx.Parse returned nil error")
	}

	recorder := httptest.NewRecorder()
	httpx.ErrorCtx(request.Context(), recorder, parseErr)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var envelope Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body = %s", err, recorder.Body.String())
	}
	if envelope.Code != string(apperror.CodeInvalidArgument) || envelope.Message != "invalid request: malformed JSON body" {
		t.Fatalf("envelope = %+v", envelope)
	}
}
