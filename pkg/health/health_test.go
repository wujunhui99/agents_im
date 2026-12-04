package health

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLivenessHandlerReportsOK(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	LivenessHandler("message-api").ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var report Report
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode liveness response: %v", err)
	}
	if report.Status != StatusOK || report.Service != "message-api" {
		t.Fatalf("unexpected liveness report: %+v", report)
	}
}

func TestReadinessHandlerReportsReady(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()

	ReadinessHandler("msggateway", func(*http.Request) []Check {
		return []Check{
			ComponentCheck("message_logic", true, "configured"),
			ComponentCheck("presence_store", true, "configured"),
		}
	}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var report Report
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode readiness response: %v", err)
	}
	if report.Status != StatusReady || len(report.Checks) != 2 {
		t.Fatalf("unexpected readiness report: %+v", report)
	}
}

func TestReadinessHandlerReportsUnavailable(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()

	ReadinessHandler("msggateway", func(*http.Request) []Check {
		return []Check{
			ComponentCheck("message_logic", false, "not configured"),
		}
	}).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}

	var report Report
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode readiness response: %v", err)
	}
	if report.Status != StatusNotReady || report.Checks[0].Status != StatusNotReady {
		t.Fatalf("unexpected readiness report: %+v", report)
	}
}

func TestOptionalCheckFailureKeepsReadiness(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()

	ReadinessHandler("mcp-gateway", func(*http.Request) []Check {
		return []Check{
			ComponentCheck("postgres", true, "ping ok"),
			OptionalComponentCheck("resource_rpc", false, "tcp dial failed"),
		}
	}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var report Report
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode readiness response: %v", err)
	}
	if report.Status != StatusReady {
		t.Fatalf("optional failure must not fail readiness: %+v", report)
	}
	if len(report.Checks) != 2 || report.Checks[1].Status != StatusNotReady || !report.Checks[1].Optional {
		t.Fatalf("optional check not reported correctly: %+v", report.Checks)
	}
}

func TestRequiredCheckFailureAfterOptionalCheckStillFails(t *testing.T) {
	report := Readiness("mcp-gateway", time.Unix(0, 0), []Check{
		OptionalComponentCheck("resource_rpc", false, "tcp dial failed"),
		ComponentCheck("postgres", false, "ping failed"),
	})
	if report.Status != StatusNotReady {
		t.Fatalf("required failure must fail readiness: %+v", report)
	}
}
