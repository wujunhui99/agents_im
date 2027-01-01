package observability

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/propagation"
)

func TestTraceMiddlewarePropagatesHeadersAndContext(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz?debug=true", nil)
	req.Header.Set(HeaderTraceID, "4bf92f3577b34da6a3ce929d0e0e4736")
	req.Header.Set(HeaderRequestID, "req_test_123")
	rec := httptest.NewRecorder()

	TraceMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := TraceIDFromContext(r.Context()); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Fatalf("trace id not propagated: %q", got)
		}
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	if got := rec.Header().Get(HeaderTraceID); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace response header not set: %q", got)
	}
	if got := rec.Header().Get(HeaderRequestID); got != "req_test_123" {
		t.Fatalf("request response header not set: %q", got)
	}
}

func TestTraceContextFallsBackToTraceparent(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderTraceparent, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	traceContext := TraceContextFromHTTPRequest(req)

	if traceContext.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("unexpected trace id from traceparent: %+v", traceContext)
	}
}

func TestNewTraceContextGeneratesCanonicalOTelTraceID(t *testing.T) {
	traceContext := NewTraceContext("", "")

	if !isCanonicalTraceIDForTest(traceContext.TraceID) {
		t.Fatalf("trace id should be canonical OTel hex, got %q", traceContext.TraceID)
	}
	if traceContext.RequestID != traceContext.TraceID {
		t.Fatalf("request id should default to trace id, got %+v", traceContext)
	}
}

func TestTraceContextInjectExtractsW3CPropagation(t *testing.T) {
	parent := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	ctx := ContextWithTrace(context.Background(), TraceContext{
		TraceID:     "4bf92f3577b34da6a3ce929d0e0e4736",
		RequestID:   "req_w3c_1",
		TraceParent: parent,
		TraceState:  "rojo=00f067aa0ba902b7",
	})
	carrier := propagation.MapCarrier{}

	InjectTraceContext(ctx, carrier)
	extracted := ExtractTraceContext(context.Background(), carrier)

	if extracted.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("extracted trace id = %q", extracted.TraceID)
	}
	if extracted.TraceParent != parent {
		t.Fatalf("traceparent not preserved: %+v", extracted)
	}
	if extracted.TraceState != "rojo=00f067aa0ba902b7" {
		t.Fatalf("tracestate not preserved: %+v", extracted)
	}
}

func TestResolveTracingConfigDisabledAndBadEnabledConfig(t *testing.T) {
	disabled, err := ResolveTracingConfig(TracingConfig{}, "message-api")
	if err != nil {
		t.Fatalf("disabled tracing should not require endpoint: %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("tracing should be disabled by default: %+v", disabled)
	}
	if disabled.ServiceName != "message-api" || disabled.Environment == "" {
		t.Fatalf("default service/env mismatch: %+v", disabled)
	}

	_, err = ResolveTracingConfig(TracingConfig{
		Enabled:      true,
		ServiceName:  "message-api",
		OTLPEndpoint: "",
	}, "message-api")
	if err == nil || !strings.Contains(err.Error(), "OTLP endpoint") {
		t.Fatalf("enabled tracing without endpoint should fail visibly, got %v", err)
	}

	_, err = ResolveTracingConfig(TracingConfig{
		Enabled:      true,
		ServiceName:  "message-api",
		OTLPEndpoint: "otel-collector:4317",
		Protocol:     "smtp",
	}, "message-api")
	if err == nil || !strings.Contains(err.Error(), "protocol") {
		t.Fatalf("unsupported tracing protocol should fail visibly, got %v", err)
	}
}

func TestRouteTemplateSanitizesDynamicSegmentsAndSystemRoutes(t *testing.T) {
	cases := map[string]string{
		"/healthz":                             "/healthz",
		"/readyz":                              "/readyz",
		"/metrics":                             "/metrics",
		"/messages/msg_01HXYZ1234567890abcdef": "/messages/:id",
		"/admin/llm-traces/4bf92f3577b34da6a3ce929d0e0e4736": "/admin/llm-traces/:trace_id",
		"/users/1001/friends":                                "/users/:id/friends",
		"/ws":                                                "/ws",
	}
	for input, want := range cases {
		if got := RouteTemplate(input); got != want {
			t.Fatalf("RouteTemplate(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestTraceUIURLUsesGrafanaTempoExplore(t *testing.T) {
	got := TraceUIURL("https://grafana.agenticim.xyz", "4bf92f3577b34da6a3ce929d0e0e4736")
	if !strings.HasPrefix(got, "https://grafana.agenticim.xyz/explore?") {
		t.Fatalf("TraceUIURL should point at Grafana Explore, got %q", got)
	}
	if !strings.Contains(got, "Tempo") || !strings.Contains(got, "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Fatalf("TraceUIURL should include Tempo datasource and trace ID, got %q", got)
	}
	if got := TraceUIURL("https://grafana.agenticim.xyz/", "not a trace"); got != "" {
		t.Fatalf("invalid trace id should not build URL, got %q", got)
	}
}

func TestTraceMiddlewareLogsClientIPFromForwardedHeaders(t *testing.T) {
	cases := []struct {
		name       string
		xff        []string
		realIP     string
		remoteAddr string
		want       string
	}{
		{name: "xff first hop", xff: []string{"203.0.113.7, 10.42.0.1"}, realIP: "198.51.100.9", remoteAddr: "10.42.0.8:5555", want: "203.0.113.7"},
		{name: "xff across header values", xff: []string{"", "203.0.113.8, 10.42.0.1"}, remoteAddr: "10.42.0.8:5555", want: "203.0.113.8"},
		{name: "x-real-ip fallback", realIP: "198.51.100.9", remoteAddr: "10.42.0.8:5555", want: "198.51.100.9"},
		{name: "invalid forwarded values fall back to remote addr", xff: []string{"not-an-ip"}, realIP: "also-not-an-ip", remoteAddr: "192.0.2.10:5555", want: "192.0.2.10"},
		{name: "remote addr fallback", remoteAddr: "192.0.2.11:5555", want: "192.0.2.11"},
		{name: "ipv6 forwarded hop", xff: []string{"2001:db8::1, 10.42.0.1"}, remoteAddr: "10.42.0.8:5555", want: "2001:db8::1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/c/auth/session", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, value := range tc.xff {
				req.Header.Add("X-Forwarded-For", value)
			}
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			rec := httptest.NewRecorder()

			previous := log.Writer()
			var buf bytes.Buffer
			log.SetOutput(&buf)
			t.Cleanup(func() { log.SetOutput(previous) })

			TraceMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(rec, req)

			line := buf.String()
			if !strings.Contains(line, "http_request ") {
				t.Fatalf("expected http_request log line, got %q", line)
			}
			if !strings.Contains(line, " client_ip="+tc.want+" ") {
				t.Fatalf("expected client_ip=%s in log line, got %q", tc.want, line)
			}
			if !strings.Contains(line, " remote_addr="+tc.remoteAddr+" ") {
				t.Fatalf("expected remote_addr=%s unchanged in log line, got %q", tc.remoteAddr, line)
			}
		})
	}
}

func TestTraceMiddlewareSkipsClientIPLogForNoisyRoutes(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "192.0.2.10:5555"
	rec := httptest.NewRecorder()

	previous := log.Writer()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })

	TraceMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, req)

	if got := buf.String(); strings.Contains(got, "http_request") {
		t.Fatalf("noisy route must not emit http_request log, got %q", got)
	}
}

func isCanonicalTraceIDForTest(value string) bool {
	if len(value) != 32 || value == "00000000000000000000000000000000" {
		return false
	}
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}
