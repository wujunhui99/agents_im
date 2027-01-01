package payment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMailboxClientGrantContract(t *testing.T) {
	var (
		gotMethod, gotPath, gotAuth, gotContentType string
		gotBody                                     map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&gotBody); err != nil {
			t.Errorf("decode grant body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"grant":{"grant_id":"gr_1","owner_account_id":"hum_owner_1"},"quota":{"total":22,"used":0}}`)
	}))
	defer srv.Close()

	client, err := NewMailboxClient(srv.URL+"/", "grant-secret-token", srv.Client())
	if err != nil {
		t.Fatalf("NewMailboxClient: %v", err)
	}
	startsAt := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	expiresAt := startsAt.AddDate(0, 12, 0)
	err = client.Grant(context.Background(), GrantRequest{
		AgentID:        "agt_1",
		Quantity:       20,
		OrderID:        testOrderIDValue,
		BuyerAccountID: "hum_buyer_1",
		StartsAt:       startsAt,
		ExpiresAt:      expiresAt,
		IdempotencyKey: "waffo:evt_1",
	})
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/internal/grants" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer grant-secret-token" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if !strings.HasPrefix(gotContentType, "application/json") {
		t.Fatalf("Content-Type = %q", gotContentType)
	}
	expected := map[string]any{
		"agent_id":         "agt_1",
		"quantity":         "20",
		"source":           "mailpay",
		"order_id":         testOrderIDValue,
		"order_line_id":    "1",
		"buyer_account_id": "hum_buyer_1",
		"starts_at":        "2026-01-15T10:00:00Z",
		"expires_at":       "2027-01-15T10:00:00Z",
		"idempotency_key":  "waffo:evt_1",
	}
	if len(gotBody) != len(expected) {
		t.Fatalf("grant payload keys = %+v", gotBody)
	}
	for key, want := range expected {
		if fmt.Sprint(gotBody[key]) != fmt.Sprint(want) {
			t.Fatalf("payload[%s] = %#v, want %#v (payload %+v)", key, gotBody[key], want, gotBody)
		}
	}
}

func TestMailboxClientOwnerGrantContractOmitsAgentID(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&gotBody); err != nil {
			t.Errorf("decode grant body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"grant":{"grant_id":"gr_owner_1","owner_account_id":"hum_owner_1"},"quota":{"total":22,"used":0}}`)
	}))
	defer srv.Close()

	client, err := NewMailboxClient(srv.URL+"/", "grant-secret-token", srv.Client())
	if err != nil {
		t.Fatalf("NewMailboxClient: %v", err)
	}
	startsAt := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	err = client.Grant(context.Background(), GrantRequest{
		OwnerAccountID: "hum_owner_1",
		Quantity:       20,
		OrderID:        testOrderIDValue,
		BuyerAccountID: "hum_buyer_1",
		StartsAt:       startsAt,
		ExpiresAt:      startsAt.AddDate(0, 12, 0),
		IdempotencyKey: "waffo:evt_owner_1",
	})
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if _, hasAgent := gotBody["agent_id"]; hasAgent {
		t.Fatalf("owner grant payload must omit empty agent_id: %+v", gotBody)
	}
	expected := map[string]any{
		"owner_account_id": "hum_owner_1",
		"quantity":         "20",
		"source":           "mailpay",
		"order_id":         testOrderIDValue,
		"order_line_id":    "1",
		"buyer_account_id": "hum_buyer_1",
		"starts_at":        "2026-01-15T10:00:00Z",
		"expires_at":       "2027-01-15T10:00:00Z",
		"idempotency_key":  "waffo:evt_owner_1",
	}
	if len(gotBody) != len(expected) {
		t.Fatalf("grant payload keys = %+v", gotBody)
	}
	for key, want := range expected {
		if fmt.Sprint(gotBody[key]) != fmt.Sprint(want) {
			t.Fatalf("payload[%s] = %#v, want %#v (payload %+v)", key, gotBody[key], want, gotBody)
		}
	}
}

func TestMailboxClientRequiresRealGrantEnvelope(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"grant only", 200, `{"grant":{"grant_id":"gr_1","owner_account_id":"hum_owner_1"}}`, true},
		{"quota only", 200, `{"quota":{"total":22}}`, true},
		{"created with grant", 201, `{"grant":{"id":"gr_1"}}`, true},
		{"grant null with quota", 200, `{"grant":null,"quota":{"total":22}}`, true},
		{"both null", 200, `{"grant":null,"quota":null}`, false},
		{"empty object", 200, `{}`, false},
		{"empty body", 200, ``, false},
		{"invalid JSON", 200, `{"grant":`, false},
		{"conflict", 409, `{"error":"conflict"}`, false},
		{"bad request", 400, `{"error":"bad"}`, false},
		{"server error", 500, `{"error":"mailbox-secret-detail"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			client, err := NewMailboxClient(srv.URL, "grant-secret-token", srv.Client())
			if err != nil {
				t.Fatalf("NewMailboxClient: %v", err)
			}
			err = client.Grant(context.Background(), GrantRequest{
				AgentID: "agt_1", Quantity: 20, OrderID: testOrderIDValue, BuyerAccountID: "hum_buyer_1",
				StartsAt: testNowValue, ExpiresAt: testNowValue.AddDate(0, 12, 0), IdempotencyKey: "waffo:evt_1",
			})
			if tc.ok && err != nil {
				t.Fatalf("expected success, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected failure, got nil")
			}
			if err != nil {
				if strings.Contains(err.Error(), "mailbox-secret-detail") || strings.Contains(err.Error(), "grant-secret-token") {
					t.Fatalf("error leaked body/token: %v", err)
				}
				var grantErr *GrantError
				if !errors.As(err, &grantErr) || grantErr.Status != tc.status {
					t.Fatalf("error = %#v, want GrantError status %d", err, tc.status)
				}
			}
		})
	}
}

func TestMailboxClientConfigAndRequestValidation(t *testing.T) {
	if _, err := NewMailboxClient("ftp://mailbox:8091", "token", nil); err == nil {
		t.Fatal("invalid mailbox scheme must fail")
	}
	if _, err := NewMailboxClient("http://mailbox:8091", "", nil); err == nil {
		t.Fatal("missing grant token must fail")
	}
	client, err := NewMailboxClient("http://mailbox:8091", "grant-secret-token", nil)
	if err != nil {
		t.Fatalf("NewMailboxClient: %v", err)
	}
	valid := GrantRequest{
		AgentID: "agt_1", Quantity: 20, OrderID: testOrderIDValue, BuyerAccountID: "hum_buyer_1",
		StartsAt: testNowValue, ExpiresAt: testNowValue.AddDate(0, 12, 0), IdempotencyKey: "waffo:evt_1",
	}
	cases := []struct {
		name   string
		mutate func(*GrantRequest)
	}{
		{"missing owner and agent", func(req *GrantRequest) { req.AgentID = ""; req.OwnerAccountID = "" }},
		{"missing order", func(req *GrantRequest) { req.OrderID = "" }},
		{"missing buyer", func(req *GrantRequest) { req.BuyerAccountID = "" }},
		{"missing idempotency key", func(req *GrantRequest) { req.IdempotencyKey = "" }},
		{"non-positive quantity", func(req *GrantRequest) { req.Quantity = 0 }},
		{"zero starts_at", func(req *GrantRequest) { req.StartsAt = time.Time{} }},
		{"expires before starts", func(req *GrantRequest) { req.ExpiresAt = req.StartsAt.Add(-time.Hour) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := valid
			tc.mutate(&req)
			if err := client.Grant(context.Background(), req); err == nil {
				t.Fatal("invalid grant request must fail")
			}
		})
	}
}
