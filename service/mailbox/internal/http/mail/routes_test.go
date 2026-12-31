package mail

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
)

func TestMailBFFRouteTableIsPublicAndComplete(t *testing.T) {
	cfg, err := httproute.Parse(routesYAML)
	if err != nil {
		t.Fatalf("parse routes.yaml: %v", err)
	}
	if cfg.Version != httproute.Version {
		t.Fatalf("version = %d, want %d", cfg.Version, httproute.Version)
	}
	if cfg.Defaults.Auth.Required == nil || *cfg.Defaults.Auth.Required {
		t.Fatalf("defaults.auth must be public, got %+v", cfg.Defaults.Auth)
	}
	want := map[string]string{
		"GET /c/mailbox/plans":                                                            "mail.get_plans",
		"POST /c/mailbox/agents/:agent_id/orders":                                         "mail.create_order",
		"GET /c/mailbox/orders/:order_id":                                                 "mail.get_order",
		"GET /c/mailbox/agents":                                                           "mail.list_agents",
		"GET /c/mailbox/agents/:agent_id/summary":                                         "mail.get_agent_summary",
		"POST /c/mailbox/agents/:agent_id/mailboxes":                                      "mail.claim_mailbox",
		"GET /c/mailbox/agents/:agent_id/domains":                                         "mail.list_domains",
		"GET /c/mailbox/agents/:agent_id/mailboxes/:mailbox_id/messages":                  "mail.list_messages",
		"GET /c/mailbox/agents/:agent_id/mailboxes/:mailbox_id/messages/:message_id":      "mail.get_message",
		"GET /c/mailbox/organizations/:org_id/mailboxes":                                  "mail.list_organization_mailboxes",
		"GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages":             "mail.list_organization_messages",
		"GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages/:message_id": "mail.get_organization_message",
		"PUT /c/mailbox/agents/:agent_id/mailboxes/:mailbox_id/organization":              "mail.assign_mailbox_organization",
		"DELETE /c/mailbox/agents/:agent_id/mailboxes/:mailbox_id/organization":           "mail.remove_mailbox_organization",
	}
	if len(cfg.Routes) != len(want) {
		t.Fatalf("routes = %d, want %d", len(cfg.Routes), len(want))
	}
	for _, route := range cfg.Routes {
		key := route.Method + " " + route.Path
		expected, ok := want[key]
		if !ok {
			t.Errorf("unexpected route %q", key)
			continue
		}
		if route.Handler != expected {
			t.Errorf("route %s handler = %q, want %q", key, route.Handler, expected)
		}
		if route.Kind != httproute.KindHandler {
			t.Errorf("route %s kind = %q, want handler", key, route.Kind)
		}
		if route.Auth.Required != nil || route.Auth.Roles != nil {
			t.Errorf("route %s must inherit public auth without roles, got %+v", key, route.Auth)
		}
		if route.RateLimit != nil {
			t.Errorf("route %s must not configure rate_limit", key)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing routes: %v", want)
	}
}

func TestNewHandlerPropagatesTrustedIdentityAndPathParams(t *testing.T) {
	env := newTestEnv(t,
		jsonHandler(http.StatusOK, `{"messages":[{"id":"msg_1"}],"next_cursor":""}`),
		jsonHandler(http.StatusOK, `{"order":{"id":"mord_1","buyer_account_id":"`+testHumanPublicID+`","agent_id":"`+testAgentPublicID+`","status":"pending"}}`),
	)
	handler, err := NewHandler(env.svc)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	t.Run("public plans uses new mailpay path", func(t *testing.T) {
		env.mailpay.handler = jsonHandler(http.StatusOK, `{"unit_price_usd":"0.20","min_quantity":20,"term_months":12,"currency":"USD","providers":[],"default_provider":"waffo"}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/plans", nil)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailpay.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/mailpay/catalog" {
			t.Fatalf("mailpay call = %s %s", call.method, call.path)
		}
	})

	t.Run("orders route restores claims and agent path variable", func(t *testing.T) {
		env.mailpay.handler = jsonHandler(http.StatusOK, `{"order":{"id":"mord_1","buyer_account_id":"`+testHumanPublicID+`","agent_id":"`+testAgentPublicID+`","status":"pending"}}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/c/mailbox/agents/"+testAgentPublicID+"/orders", strings.NewReader(`{"quantity":20,"provider":"waffo"}`))
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailpay.LastCall(t)
		if call.method != http.MethodPost || call.path != "/internal/mailpay/orders" {
			t.Fatalf("mailpay call = %s %s", call.method, call.path)
		}
		var forwarded map[string]any
		if err := json.Unmarshal(call.body, &forwarded); err != nil {
			t.Fatalf("decode forwarded body: %v", err)
		}
		if forwarded["agent_id"] != testAgentPublicID || forwarded["buyer_account_id"] != testHumanPublicID {
			t.Fatalf("forwarded body = %v", forwarded)
		}
	})

	t.Run("messages route passes multiple path variables", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/agents/"+testAgentPublicID+"/mailboxes/mbx_1/messages?limit=5", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailbox.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/inbox" {
			t.Fatalf("mailbox call = %s %s", call.method, call.path)
		}
		if call.agentID != testAgentPublicID || call.query.Get("mailbox_id") != "mbx_1" || call.query.Get("limit") != "5" {
			t.Fatalf("mailbox call headers/query = agent:%q query:%v", call.agentID, call.query)
		}
	})

	t.Run("organization route uses social RPC and public org id", func(t *testing.T) {
		env.orgs.org = &orgpb.Organization{OrgId: "1", PublicOrgId: testOrgPublicID}
		env.mailbox.handler = jsonHandler(http.StatusOK, `{"mailboxes":[]}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/organizations/1/mailboxes", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailbox.LastCall(t)
		if call.path != "/internal/organizations/"+testOrgPublicID+"/mailboxes" || call.agentID != "" {
			t.Fatalf("mailbox call = %s agent=%q", call.path, call.agentID)
		}
	})
}

func TestNewHandlerProtectedRoutesRejectAnonymousRequests(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{}`), jsonHandler(http.StatusOK, `{}`))
	handler, err := NewHandler(env.svc)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/c/mailbox/agents/" + testAgentPublicID + "/orders", `{"quantity":20,"provider":"waffo"}`},
		{http.MethodGet, "/c/mailbox/orders/mord_1", ""},
		{http.MethodGet, "/c/mailbox/agents", ""},
		{http.MethodGet, "/c/mailbox/agents/" + testAgentPublicID + "/summary", ""},
		{http.MethodPost, "/c/mailbox/agents/" + testAgentPublicID + "/mailboxes", `{"prefix":"alice"}`},
		{http.MethodGet, "/c/mailbox/agents/" + testAgentPublicID + "/domains", ""},
		{http.MethodGet, "/c/mailbox/agents/" + testAgentPublicID + "/mailboxes/mbx_1/messages", ""},
		{http.MethodGet, "/c/mailbox/agents/" + testAgentPublicID + "/mailboxes/mbx_1/messages/msg_1", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes/mbx_1/messages", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes/mbx_1/messages/msg_1", ""},
		{http.MethodPut, "/c/mailbox/agents/" + testAgentPublicID + "/mailboxes/mbx_1/organization", `{"org_id":"1"}`},
		{http.MethodDelete, "/c/mailbox/agents/" + testAgentPublicID + "/mailboxes/mbx_1/organization", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, body)
			handler.ServeHTTP(recorder, req)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", recorder.Code, recorder.Body.String())
			}
			if env := decodeEnvelope(t, recorder); env.Code != "UNAUTHENTICATED" {
				t.Fatalf("code = %q, want UNAUTHENTICATED", env.Code)
			}
		})
	}
	if len(env.users.Calls()) != 0 || len(env.accounts.Calls()) != 0 || len(env.orgs.Calls()) != 0 ||
		len(env.mailbox.Calls()) != 0 || len(env.mailpay.Calls()) != 0 {
		t.Fatalf("anonymous requests must not reach upstreams")
	}
}

func setTrustedHumanHeaders(header http.Header) {
	header.Set("X-Agents-User-Id", testHumanInternalID)
	header.Set("X-Agents-Public-User-Id", testHumanPublicID)
	header.Set("X-Agents-Account-Type", ctxuser.AccountTypeHuman)
}
