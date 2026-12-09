package credit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientUsesDocumentedPathsAndIdempotencyKeys(t *testing.T) {
	type recorded struct {
		path   string
		header string
		body   map[string]any
	}
	var requests []recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		header := ""
		if r.Header.Get("X-Internal-Token") != "" {
			header = "internal"
		}
		if r.Header.Get("X-Admin-Token") != "" {
			header = "admin"
		}
		requests = append(requests, recorded{path: r.URL.Path, header: header, body: body})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"OK","data":{}}`))
	}))
	defer server.Close()

	client, err := New(Config{
		BaseURL:       server.URL + "/",
		InternalToken: "internal-secret",
		AdminToken:    "admin-secret",
		Currency:      "usd",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	if err := client.Reserve(ctx, "user", "hum_x", "run_1", "5.0000"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := client.ChargeExtra(ctx, "user", "hum_x", "run_1", "0.5000"); err != nil {
		t.Fatalf("ChargeExtra: %v", err)
	}
	if err := client.Refund(ctx, "user", "hum_x", "run_1", "1.5000", "failed"); err != nil {
		t.Fatalf("Refund: %v", err)
	}

	if len(requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(requests))
	}
	reserve := requests[0]
	if reserve.path != "/credit/spend" || reserve.header != "internal" {
		t.Fatalf("reserve = %+v", reserve)
	}
	if reserve.body["biz_id"] != "run_1:reserve" || reserve.body["biz_type"] != "agent_run" {
		t.Fatalf("reserve body = %+v", reserve.body)
	}
	if reserve.body["currency"] != "USD" {
		t.Fatalf("currency = %v, want USD", reserve.body["currency"])
	}
	extra := requests[1]
	if extra.path != "/credit/spend" || extra.body["biz_id"] != "run_1:extra" {
		t.Fatalf("extra = %+v", extra)
	}
	refund := requests[2]
	if refund.path != "/admin/credit/grant" || refund.header != "admin" {
		t.Fatalf("refund = %+v", refund)
	}
	if refund.body["idempotency_key"] != "run_1:refund" || refund.body["grant_kind"] != "permanent" {
		t.Fatalf("refund body = %+v", refund.body)
	}
}

func TestClientFailsOnMissingCredentialAndHTTPError(t *testing.T) {
	client, err := New(Config{BaseURL: "http://127.0.0.1:1", Currency: "USD"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Reserve(context.Background(), "user", "hum_x", "run_1", "1.0000"); err == nil {
		t.Fatal("expected missing internal token error")
	}
	if err := client.Refund(context.Background(), "user", "hum_x", "run_1", "1.0000", "x"); err == nil {
		t.Fatal("expected missing admin token error")
	}
}
