package gateway_test

import (
	"context"
	"io"
	"log"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
)

type fakeBillingMailBackend struct {
	*fakeMailBackend
	plans     *backend.MailPlans
	order     *backend.MailOrder
	plansErr  error
	orderErr  error
	lastOrder [3]string
}

func (f *fakeBillingMailBackend) GetMailPlans(context.Context) (*backend.MailPlans, error) {
	if f.plansErr != nil {
		return nil, f.plansErr
	}
	return f.plans, nil
}

func (f *fakeBillingMailBackend) GetMailOrder(_ context.Context, orderID, agentID, actAccountID string) (*backend.MailOrder, error) {
	f.lastOrder = [3]string{orderID, agentID, actAccountID}
	if f.orderErr != nil {
		return nil, f.orderErr
	}
	return f.order, nil
}

func newBillingEnv(t *testing.T, mail backend.MailBackend) *testEnv {
	t.Helper()
	cfg := config.Config{
		Name:       "mcp-gateway",
		PublicURL:  testPublic,
		IssuerURL:  testIssuer,
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:  config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
	}
	be := &parityBackend{fakeBackend: &fakeBackend{}}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	validator := auth.New(tokens, cfg.PublicURL, cfg.IssuerURL, cfg.PublicURL+"/.well-known/oauth-protected-resource", revocationFake{active: true})
	srv := gateway.New(gateway.Options{
		Config:    cfg,
		Backend:   be,
		Mail:      mail,
		Audit:     audit,
		Validator: validator,
		Logger:    log.New(io.Discard, "", 0),
	})
	return &testEnv{handler: srv.Handler(), tokens: tokens, audit: audit}
}

func TestMailBillingToolsListedAndReadOnly(t *testing.T) {
	env := newBillingEnv(t, &fakeBillingMailBackend{fakeMailBackend: &fakeMailBackend{}})
	tools := env.listTools(t, scope.MailRead)
	for _, name := range []string{"get_mail_plans", "get_mail_order"} {
		tool := findTool(t, tools, name)
		if tool.Meta["agents_im/scope"] != scope.MailRead {
			t.Fatalf("%s scope = %v", name, tool.Meta["agents_im/scope"])
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Fatalf("%s annotations = %+v", name, tool.Annotations)
		}
		if tool.Annotations.Title == "" || tool.Annotations.Title == name || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint || tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Fatalf("%s annotations = %+v, want readable title with destructive=false openWorld=false", name, tool.Annotations)
		}
	}
	if _, ok := findAllToolNames(tools)["create_mail_order"]; ok {
		t.Fatal("creating/paying mail orders must not be exposed over MCP")
	}
}

func findAllToolNames(result listToolsResult) map[string]bool {
	out := make(map[string]bool, len(result.Tools))
	for _, tool := range result.Tools {
		out[tool.Name] = true
	}
	return out
}

func TestMailBillingToolsForwardAndValidate(t *testing.T) {
	fake := &fakeBillingMailBackend{
		fakeMailBackend: &fakeMailBackend{},
		plans: &backend.MailPlans{
			UnitPriceUSD: "0.20", MinQuantity: 20, TermMonths: 12, Currency: "USD",
			Providers: []backend.MailPlanProvider{{ID: "waffo", Label: "Waffo", Available: true}}, DefaultProvider: "waffo",
		},
		order: &backend.MailOrder{ID: "ord_1", AgentID: testAgentID, Quantity: 20, AmountUSD: "4.00", Currency: "USD", Status: "granted"},
	}
	env := newBillingEnv(t, fake)

	plans := env.callTool(t, scope.MailRead, "get_mail_plans", map[string]any{})
	if plans.IsError {
		t.Fatalf("get_mail_plans failed: %s", plans.text())
	}
	if plans.StructuredContent["unit_price_usd"] != "0.20" || plans.StructuredContent["min_quantity"] != float64(20) {
		t.Fatalf("plans = %+v", plans.StructuredContent)
	}

	missing := env.callTool(t, scope.MailRead, "get_mail_order", map[string]any{})
	assertStructuredError(t, missing, "INVALID_ARGUMENT", "order_id", "order_id is required")
	order := env.callTool(t, scope.MailRead, "get_mail_order", map[string]any{"order_id": "ord_1"})
	if order.IsError {
		t.Fatalf("get_mail_order failed: %s", order.text())
	}
	if fake.lastOrder != [3]string{"ord_1", testAgentID, ""} {
		t.Fatalf("get_mail_order forwarded = %+v", fake.lastOrder)
	}
	data, _ := order.StructuredContent["order"].(map[string]any)
	if data["status"] != "granted" || data["amount_usd"] != "4.00" {
		t.Fatalf("order = %+v", order.StructuredContent)
	}

	fake.orderErr = apperror.NotFound("order not found")
	notFound := env.callTool(t, scope.MailRead, "get_mail_order", map[string]any{"order_id": "ord_other"})
	assertStructuredError(t, notFound, "NOT_FOUND", "", "order not found")
}

func TestMailBillingToolsFailClosedWithoutMailpay(t *testing.T) {
	env := newBillingEnv(t, &fakeMailBackend{})
	plans := env.callTool(t, scope.MailRead, "get_mail_plans", map[string]any{})
	assertStructuredError(t, plans, "INTERNAL", "", "mail billing backend is not configured")
	order := env.callTool(t, scope.MailRead, "get_mail_order", map[string]any{"order_id": "ord_1"})
	assertStructuredError(t, order, "INTERNAL", "", "mail billing backend is not configured")
}
