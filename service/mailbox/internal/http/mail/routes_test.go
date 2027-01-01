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
		"POST /c/mailbox/orders":                                                          "mail.create_order",
		"GET /c/mailbox/orders/:order_id":                                                 "mail.get_order",
		"GET /c/mailbox/summary":                                                          "mail.get_summary",
		"POST /c/mailbox/mailboxes":                                                       "mail.claim_mailbox",
		"GET /c/mailbox/domains":                                                          "mail.list_domains",
		"GET /c/mailbox/mailboxes/:mailbox_id/messages":                                   "mail.list_messages",
		"GET /c/mailbox/mailboxes/:mailbox_id/messages/:message_id":                       "mail.get_message",
		"PUT /c/mailbox/mailboxes/:mailbox_id/organization":                               "mail.assign_mailbox_organization",
		"DELETE /c/mailbox/mailboxes/:mailbox_id/organization":                            "mail.remove_mailbox_organization",
		"GET /c/mailbox/organizations/:org_id/mailboxes":                                  "mail.list_organization_mailboxes",
		"GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages":             "mail.list_organization_messages",
		"GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages/:message_id": "mail.get_organization_message",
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
	for _, legacy := range []string{"/c/mailbox/agents", "/c/mailbox/agents/:agent_id/summary"} {
		for _, route := range cfg.Routes {
			if route.Path == legacy || strings.HasPrefix(route.Path, legacy+"/") {
				t.Fatalf("legacy Agent route must be removed, found %s %s", route.Method, route.Path)
			}
		}
	}
}

func TestNewHandlerPropagatesTrustedIdentityAndPathParams(t *testing.T) {
	env := newTestEnv(t,
		jsonHandler(http.StatusOK, `{"messages":[{"id":"msg_1"}],"next_cursor":""}`),
		jsonHandler(http.StatusOK, `{"order":{"id":"mord_1","buyer_account_id":"`+testHumanPublicID+`","owner_account_id":"`+testHumanPublicID+`","status":"pending"}}`),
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

	t.Run("orders route is human scoped and forwards owner_account_id", func(t *testing.T) {
		env.mailpay.handler = jsonHandler(http.StatusOK, `{"order":{"id":"mord_1","buyer_account_id":"`+testHumanPublicID+`","owner_account_id":"`+testHumanPublicID+`","status":"pending"}}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/c/mailbox/orders", strings.NewReader(`{"quantity":20,"provider":"waffo"}`))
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
		if forwarded["owner_account_id"] != testHumanPublicID || forwarded["buyer_account_id"] != testHumanPublicID {
			t.Fatalf("forwarded body = %v", forwarded)
		}
		if _, present := forwarded["agent_id"]; present {
			t.Fatalf("forwarded body must not include agent_id: %v", forwarded)
		}
	})

	t.Run("human summary uses session owner id instead of client headers", func(t *testing.T) {
		env.mailbox.handler = jsonHandler(http.StatusOK, `{"mailboxes":[],"quota":{}}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/summary", nil)
		setTrustedHumanHeaders(req.Header)
		req.Header.Set("X-Mail-Owner-ID", "hum_client_override")
		req.Header.Set("X-Agent-ID", "agt_client_override")
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailbox.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/mailboxes" {
			t.Fatalf("mailbox call = %s %s", call.method, call.path)
		}
		if call.ownerID != testHumanPublicID || call.agentID != "" {
			t.Fatalf("mailbox owner/agent header = %q/%q, want %q/none", call.ownerID, call.agentID, testHumanPublicID)
		}
	})

	t.Run("messages routes pass path variables and owner header", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages?limit=5", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call := env.mailbox.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/inbox" {
			t.Fatalf("mailbox call = %s %s", call.method, call.path)
		}
		if call.ownerID != testHumanPublicID || call.agentID != "" ||
			call.query.Get("mailbox_id") != "mbx_1" || call.query.Get("limit") != "5" {
			t.Fatalf("mailbox call headers/query = owner:%q agent:%q query:%v", call.ownerID, call.agentID, call.query)
		}

		env.mailbox.handler = jsonHandler(http.StatusOK, `{"message":{"id":"msg_1","subject":"Hello"}}`)
		recorder = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages/msg_1", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		call = env.mailbox.LastCall(t)
		if call.method != http.MethodGet || call.path != "/internal/messages/msg_1" ||
			call.ownerID != testHumanPublicID || call.agentID != "" ||
			call.query.Get("mailbox_id") != "mbx_1" {
			t.Fatalf("mailbox message call = %s %s owner=%q agent=%q query=%v", call.method, call.path, call.ownerID, call.agentID, call.query)
		}
	})

	t.Run("human with no agent can claim, list, and read mail", func(t *testing.T) {
		env.mailbox.handler = jsonHandler(http.StatusOK, `{"domains":["agtim.io"],"default_domain":"agtim.io"}`)
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/c/mailbox/domains", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)

		env.mailbox.handler = jsonHandler(http.StatusOK, `{"mailbox":{"id":"mbx_1","address":"alice@agtim.io"},"quota":{"available_quantity":2}}`)
		recorder = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/c/mailbox/mailboxes", strings.NewReader(`{"prefix":"alice","domain":"agtim.io"}`))
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		claimCall := env.mailbox.LastCall(t)
		if claimCall.method != http.MethodPost || claimCall.path != "/internal/mailboxes/claim" ||
			claimCall.ownerID != testHumanPublicID || claimCall.agentID != "" {
			t.Fatalf("claim call = %s %s owner=%q agent=%q", claimCall.method, claimCall.path, claimCall.ownerID, claimCall.agentID)
		}

		env.mailbox.handler = jsonHandler(http.StatusOK, `{"messages":[{"id":"msg_1","subject":"Hello"}],"next_cursor":""}`)
		recorder = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages?limit=20", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		listCall := env.mailbox.LastCall(t)
		if listCall.method != http.MethodGet || listCall.path != "/internal/inbox" ||
			listCall.ownerID != testHumanPublicID || listCall.agentID != "" {
			t.Fatalf("list call = %s %s owner=%q agent=%q", listCall.method, listCall.path, listCall.ownerID, listCall.agentID)
		}

		env.mailbox.handler = jsonHandler(http.StatusOK, `{"message":{"id":"msg_1","subject":"Hello","is_read":true}}`)
		recorder = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages/msg_1", nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		requireOK(t, recorder)
		readCall := env.mailbox.LastCall(t)
		if readCall.method != http.MethodGet || readCall.path != "/internal/messages/msg_1" ||
			readCall.ownerID != testHumanPublicID || readCall.agentID != "" {
			t.Fatalf("read call = %s %s owner=%q agent=%q", readCall.method, readCall.path, readCall.ownerID, readCall.agentID)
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
		if call.path != "/internal/organizations/"+testOrgPublicID+"/mailboxes" || call.ownerID != "" || call.agentID != "" {
			t.Fatalf("mailbox call = %s owner=%q agent=%q", call.path, call.ownerID, call.agentID)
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
		{http.MethodPost, "/c/mailbox/orders", `{"quantity":20,"provider":"waffo"}`},
		{http.MethodGet, "/c/mailbox/orders/mord_1", ""},
		{http.MethodGet, "/c/mailbox/summary", ""},
		{http.MethodPost, "/c/mailbox/mailboxes", `{"prefix":"alice"}`},
		{http.MethodGet, "/c/mailbox/domains", ""},
		{http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages", ""},
		{http.MethodGet, "/c/mailbox/mailboxes/mbx_1/messages/msg_1", ""},
		{http.MethodPut, "/c/mailbox/mailboxes/mbx_1/organization", `{"org_id":"1"}`},
		{http.MethodDelete, "/c/mailbox/mailboxes/mbx_1/organization", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes/mbx_1/messages", ""},
		{http.MethodGet, "/c/mailbox/organizations/1/mailboxes/mbx_1/messages/msg_1", ""},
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
	if len(env.users.Calls()) != 0 || len(env.orgs.Calls()) != 0 ||
		len(env.mailbox.Calls()) != 0 || len(env.mailpay.Calls()) != 0 {
		t.Fatalf("anonymous requests must not reach upstreams")
	}
}

func TestLegacyAgentRoutesAreGone(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{}`), jsonHandler(http.StatusOK, `{}`))
	handler, err := NewHandler(env.svc)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	for _, target := range []string{
		"/c/mailbox/agents",
		"/c/mailbox/agents/agt_agent/summary",
		"/c/mailbox/agents/agt_agent/mailboxes",
		"/c/mailbox/agents/agt_agent/mailboxes/mbx_1/messages",
		"/c/mailbox/agents/agt_agent/orders",
	} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		setTrustedHumanHeaders(req.Header)
		handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404; body=%s", target, recorder.Code, recorder.Body.String())
		}
	}
}

func setTrustedHumanHeaders(header http.Header) {
	header.Set("X-Agents-User-Id", testHumanInternalID)
	header.Set("X-Agents-Public-User-Id", testHumanPublicID)
	header.Set("X-Agents-Account-Type", ctxuser.AccountTypeHuman)
}
