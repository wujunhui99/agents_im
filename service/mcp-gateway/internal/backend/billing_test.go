package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

func TestMailBillingPlansAndOrderProjection(t *testing.T) {
	var gotAuth, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/mailpay/catalog":
			_, _ = w.Write([]byte(`{"unit_price_usd":"0.20","min_quantity":20,"term_months":12,"currency":"USD","providers":[{"id":"waffo","label":"Waffo","available":true}],"default_provider":"waffo"}`))
		case "/internal/mailpay/orders/ord_1":
			_, _ = w.Write([]byte(`{"order":{"id":"ord_1","buyer_account_id":"hum_BUYER","agent_id":"agt_AAAAAAAAAAAAAAAAAAAAAA","quantity":20,"unit_price_usd":"0.20","amount_usd":"4.00","currency":"USD","term_months":12,"provider":"waffo","status":"granted","checkout_url":"https://pay.example/secret","created_at":"2026-01-01T00:00:00Z"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"order_not_found","message":"order not found"}}`))
		}
	}))
	defer server.Close()

	mail := WithMailBilling(nil, server.URL, "internal-token", time.Second)
	billing, ok := mail.(MailBillingBackend)
	if !ok {
		t.Fatal("WithMailBilling must implement MailBillingBackend")
	}
	ctx := context.Background()
	plans, err := billing.GetMailPlans(ctx)
	if err != nil {
		t.Fatalf("GetMailPlans: %v", err)
	}
	if gotAuth != "Bearer internal-token" || gotPath != "/internal/mailpay/catalog" {
		t.Fatalf("catalog request = auth:%q path:%q", gotAuth, gotPath)
	}
	if plans.UnitPriceUSD != "0.20" || plans.MinQuantity != 20 || len(plans.Providers) != 1 || plans.DefaultProvider != "waffo" {
		t.Fatalf("plans = %+v", plans)
	}

	order, err := billing.GetMailOrder(ctx, "ord_1", capAgentID, "hum_BUYER")
	if err != nil {
		t.Fatalf("GetMailOrder: %v", err)
	}
	if order.ID != "ord_1" || order.AmountUSD != "4.00" || order.Status != "granted" || order.AgentID != capAgentID {
		t.Fatalf("order = %+v", order)
	}
	raw, _ := json.Marshal(order)
	if strings.Contains(string(raw), "checkout_url") || strings.Contains(string(raw), "buyer") || strings.Contains(string(raw), "secret") {
		t.Fatalf("order projection leaked buyer/checkout: %s", raw)
	}

	// Agent mismatch or human buyer mismatch are indistinguishable NOT_FOUND.
	for _, tc := range []struct{ agent, act string }{
		{"agt_ZZZZZZZZZZZZZZZZZZZZZZ", "hum_BUYER"},
		{capAgentID, "hum_OTHER"},
	} {
		_, err := billing.GetMailOrder(ctx, "ord_1", tc.agent, tc.act)
		if err == nil {
			t.Fatalf("ownership check (%+v) must fail", tc)
		} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeNotFound {
			t.Fatalf("ownership error = %v", err)
		}
	}

	// A client_credentials token has no human act: agent ownership is enough.
	if _, err := billing.GetMailOrder(ctx, "ord_1", capAgentID, ""); err != nil {
		t.Fatalf("agent-only order read: %v", err)
	}

	if _, err := billing.GetMailOrder(ctx, " ", capAgentID, ""); err == nil {
		t.Fatal("empty order_id must fail")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeInvalidArgument || appErr.Field != "order_id" {
		t.Fatalf("empty order_id error = %v", err)
	}
	if _, err := billing.GetMailOrder(ctx, "missing", capAgentID, ""); err == nil {
		t.Fatal("missing order must fail")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeNotFound {
		t.Fatalf("missing order error = %v", err)
	}
}

func TestMailBillingUnconfiguredAndUpstreamFailure(t *testing.T) {
	if got := WithMailBilling(nil, "", "tok", time.Second); got != nil {
		t.Fatalf("WithMailBilling without base URL = %v, want base unchanged", got)
	}
	if got := WithMailBilling(nil, "http://mailpay", "", time.Second); got != nil {
		t.Fatalf("WithMailBilling without token = %v, want base unchanged", got)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	billing := WithMailBilling(nil, server.URL, "tok", time.Second).(MailBillingBackend)
	if _, err := billing.GetMailPlans(context.Background()); err == nil {
		t.Fatal("upstream failure must surface")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeServiceUnavailable {
		t.Fatalf("upstream error = %v", err)
	}
}

func TestMailBillingOrderHumanAndOwnerTargetedOwnership(t *testing.T) {
	ownerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/mailpay/orders/ord_owner" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"order":{"id":"ord_owner","buyer_account_id":"hum_BUYER","agent_id":"hum_BUYER","quantity":20,"amount_usd":"4.00","currency":"USD","status":"granted"}}`))
	}))
	defer ownerServer.Close()
	billing := WithMailBilling(nil, ownerServer.URL, "internal-token", time.Second).(MailBillingBackend)
	ctx := context.Background()

	// Human mail token: the human public subject must match buyer_account_id.
	if _, err := billing.GetMailOrder(ctx, "ord_owner", "hum_BUYER", ""); err != nil {
		t.Fatalf("human buyer order read: %v", err)
	}
	if _, err := billing.GetMailOrder(ctx, "ord_owner", "hum_OTHER", ""); err == nil {
		t.Fatal("other human must not read the order")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeNotFound {
		t.Fatalf("other human error = %v", err)
	}

	// Owner-targeted order (agent_id is the human owner): an owned Agent token
	// with the matching act human sees it; a different human or a token without
	// an acting human does not.
	if _, err := billing.GetMailOrder(ctx, "ord_owner", capAgentID, "hum_BUYER"); err != nil {
		t.Fatalf("owner-targeted order for acting human: %v", err)
	}
	for _, tc := range []struct{ subject, act string }{
		{capAgentID, "hum_OTHER"},
		{capAgentID, ""},
	} {
		if _, err := billing.GetMailOrder(ctx, "ord_owner", tc.subject, tc.act); err == nil {
			t.Fatalf("owner-targeted order (%+v) must fail", tc)
		} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeNotFound {
			t.Fatalf("owner-targeted error = %v", err)
		}
	}

	// Legacy Agent-targeted order stays visible to the human buyer as well.
	legacyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"order":{"id":"ord_legacy","buyer_account_id":"hum_BUYER","agent_id":"agt_AAAAAAAAAAAAAAAAAAAAAA","quantity":20,"amount_usd":"4.00","currency":"USD","status":"granted"}}`))
	}))
	defer legacyServer.Close()
	legacy := WithMailBilling(nil, legacyServer.URL, "internal-token", time.Second).(MailBillingBackend)
	if _, err := legacy.GetMailOrder(ctx, "ord_legacy", "hum_BUYER", ""); err != nil {
		t.Fatalf("human buyer reading legacy order: %v", err)
	}
	if _, err := legacy.GetMailOrder(ctx, "ord_legacy", capAgentID, "hum_BUYER"); err != nil {
		t.Fatalf("agent token reading legacy order: %v", err)
	}
	if _, err := legacy.GetMailOrder(ctx, "ord_legacy", "agt_ZZZZZZZZZZZZZZZZZZZZZZ", "hum_BUYER"); err == nil {
		t.Fatal("mismatched legacy agent must stay rejected")
	}
}
