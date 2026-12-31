package mail

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var varsOrganizationMailboxes = map[string]string{"org_id": "1"}
var varsOrganizationMailbox = map[string]string{"org_id": "1", "mailbox_id": "mbx_1"}
var varsOrganizationMessage = map[string]string{"org_id": "1", "mailbox_id": "mbx_1", "message_id": "msg_1"}

func TestListOrganizationMailboxesVerifiesMembershipAndUsesPublicID(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailboxes":[{"id":"mbx_1","address":"research@agtim.io","org_id":"`+testOrgPublicID+`"}]}`), nil)
	recorder := perform(ListOrganizationMailboxesHandler(env.svc), humanRequest(http.MethodGet, "/mail/organizations/1/mailboxes", "", varsOrganizationMailboxes))
	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"mailboxes"`) || !strings.Contains(string(envelope.Data), testOrgPublicID) {
		t.Fatalf("data = %s", string(envelope.Data))
	}

	orgCalls := env.orgs.Calls()
	if len(orgCalls) != 1 || orgCalls[0].GetOrgId() != "1" || orgCalls[0].GetRequesterAccountId() != testHumanInternalID {
		t.Fatalf("organization RPC calls = %+v", orgCalls)
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/organizations/"+testOrgPublicID+"/mailboxes" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailboxToken {
		t.Fatalf("mailbox authorization = %q", call.authorization)
	}
	if call.agentID != "" {
		t.Fatalf("organization shared read must not send X-Agent-ID, got %q", call.agentID)
	}
}

func TestOrganizationMailboxesRejectNonMembersAndAgents(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailboxes":[]}`), nil)
	env.orgs.err = status.Error(codes.PermissionDenied, "requester is not an organization member")
	recorder := perform(ListOrganizationMailboxesHandler(env.svc), humanRequest(http.MethodGet, "/mail/organizations/1/mailboxes", "", varsOrganizationMailboxes))
	envelope := requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if !strings.Contains(envelope.Message, "organization member") {
		t.Fatalf("error message = %q", envelope.Message)
	}
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("non-member reached mailbox service: %+v", env.mailbox.Calls())
	}

	env.orgs.err = nil
	recorder = perform(ListOrganizationMailboxesHandler(env.svc), agentTokenRequest(http.MethodGet, "/mail/organizations/1/mailboxes", "", varsOrganizationMailboxes))
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
}

func TestListOrganizationMessagesAndGetOrganizationMessage(t *testing.T) {
	env := newTestEnv(t,
		jsonHandler(http.StatusOK, `{"messages":[{"id":"msg_1","subject":"shared"}],"next_cursor":"cursor_2"}`),
		nil,
	)
	recorder := perform(ListOrganizationMessagesHandler(env.svc), humanRequest(http.MethodGet, "/mail/organizations/1/mailboxes/mbx_1/messages?limit=10&cursor=cursor_1&unread_only=true", "", varsOrganizationMailbox))
	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"next_cursor":"cursor_2"`) {
		t.Fatalf("data = %s", string(envelope.Data))
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages" {
		t.Fatalf("mailbox call = %s %s", call.method, call.path)
	}
	if call.agentID != "" {
		t.Fatalf("organization inbox must not send X-Agent-ID, got %q", call.agentID)
	}
	if call.query.Get("limit") != "10" || call.query.Get("cursor") != "cursor_1" || call.query.Get("unread_only") != "true" {
		t.Fatalf("mailbox query = %v", call.query)
	}

	env.mailbox.handler = jsonHandler(http.StatusOK, `{"message":{"id":"msg_1","subject":"shared","is_read":false}}`)
	recorder = perform(GetOrganizationMessageHandler(env.svc), humanRequest(http.MethodGet, "/mail/organizations/1/mailboxes/mbx_1/messages/msg_1", "", varsOrganizationMessage))
	envelope = requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"subject":"shared"`) {
		t.Fatalf("data = %s", string(envelope.Data))
	}
	call = env.mailbox.LastCall(t)
	if call.method != http.MethodGet || call.path != "/internal/organizations/"+testOrgPublicID+"/mailboxes/mbx_1/messages/msg_1" {
		t.Fatalf("mailbox message call = %s %s", call.method, call.path)
	}
	if call.agentID != "" {
		t.Fatalf("organization message must not send X-Agent-ID, got %q", call.agentID)
	}
}

func TestAssignAndRemoveMailboxOrganization(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailbox":{"id":"mbx_1","address":"research@agtim.io","org_id":"`+testOrgPublicID+`"}}`), nil)
	recorder := perform(
		AssignMailboxOrganizationHandler(env.svc),
		humanRequest(http.MethodPut, "/mail/agents/agt_agent/mailboxes/mbx_1/organization", `{"org_id":"1"}`, varsMailbox),
	)
	envelope := requireOK(t, recorder)
	if !strings.Contains(string(envelope.Data), testOrgPublicID) {
		t.Fatalf("data = %s", string(envelope.Data))
	}
	orgCalls := env.orgs.Calls()
	if len(orgCalls) != 1 || orgCalls[0].GetOrgId() != "1" || orgCalls[0].GetRequesterAccountId() != testHumanInternalID {
		t.Fatalf("organization RPC calls = %+v", orgCalls)
	}
	call := env.mailbox.LastCall(t)
	if call.method != http.MethodPut || call.path != "/internal/mailboxes/mbx_1/organization" {
		t.Fatalf("assign call = %s %s", call.method, call.path)
	}
	if call.authorization != "Bearer "+testMailboxToken || call.agentID != testAgentPublicID {
		t.Fatalf("assign auth headers = authorization:%q agent:%q", call.authorization, call.agentID)
	}
	var body map[string]string
	if err := json.Unmarshal(call.body, &body); err != nil || body["org_id"] != testOrgPublicID {
		t.Fatalf("assign body = %s, %v", call.body, err)
	}

	// Removing is owner-only and does not need the owner to still be an org member.
	env.orgs.calls = nil
	recorder = perform(
		RemoveMailboxOrganizationHandler(env.svc),
		humanRequest(http.MethodDelete, "/mail/agents/agt_agent/mailboxes/mbx_1/organization", "", varsMailbox),
	)
	requireOK(t, recorder)
	if len(env.orgs.Calls()) != 0 {
		t.Fatalf("remove should not call organizations RPC: %+v", env.orgs.Calls())
	}
	call = env.mailbox.LastCall(t)
	if call.method != http.MethodDelete || call.path != "/internal/mailboxes/mbx_1/organization" || call.agentID != testAgentPublicID {
		t.Fatalf("remove call = %s %s agent=%q", call.method, call.path, call.agentID)
	}
}

func TestAssignOrganizationRejectsNonMemberAndWrongAgent(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusOK, `{"mailbox":{"id":"mbx_1"}}`), nil)
	env.orgs.err = status.Error(codes.PermissionDenied, "requester is not an organization member")
	recorder := perform(
		AssignMailboxOrganizationHandler(env.svc),
		humanRequest(http.MethodPut, "/mail/agents/agt_agent/mailboxes/mbx_1/organization", `{"org_id":"1"}`, varsMailbox),
	)
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("non-member assign reached mailbox service: %+v", env.mailbox.Calls())
	}

	// The path agent id must be the human's paired Agent.
	env.orgs.err = nil
	wrongAgent := map[string]string{"agent_id": "agt_other", "mailbox_id": "mbx_1"}
	recorder = perform(
		AssignMailboxOrganizationHandler(env.svc),
		humanRequest(http.MethodPut, "/mail/agents/agt_other/mailboxes/mbx_1/organization", `{"org_id":"1"}`, wrongAgent),
	)
	requireError(t, recorder, http.StatusNotFound, "NOT_FOUND")
	if len(env.mailbox.Calls()) != 0 {
		t.Fatalf("wrong-agent assign reached mailbox service: %+v", env.mailbox.Calls())
	}

	// Missing org_id is rejected before calling either dependency.
	recorder = perform(
		AssignMailboxOrganizationHandler(env.svc),
		humanRequest(http.MethodPut, "/mail/agents/agt_agent/mailboxes/mbx_1/organization", `{}`, varsMailbox),
	)
	envelope := requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
	if !strings.Contains(envelope.Message, "org_id") {
		t.Fatalf("message = %q, want it to mention org_id", envelope.Message)
	}
}

func TestOrganizationHandlersRequireHumanAndUpstreamErrorsMap(t *testing.T) {
	env := newTestEnv(t, jsonHandler(http.StatusBadRequest, `{"error":{"code":"INVALID_ARGUMENT","message":"invalid mailbox_id","field":"mailbox_id"}}`), nil)
	recorder := perform(ListOrganizationMessagesHandler(env.svc), agentTokenRequest(http.MethodGet, "/mail/organizations/1/mailboxes/mbx_1/messages", "", varsOrganizationMailbox))
	requireError(t, recorder, http.StatusForbidden, "FORBIDDEN")

	// With a valid human the internal mailbox error keeps code/status/field.
	env.orgs.org = &orgpb.Organization{OrgId: "1", PublicOrgId: testOrgPublicID}
	recorder = perform(ListOrganizationMessagesHandler(env.svc), humanRequest(http.MethodGet, "/mail/organizations/1/mailboxes/mbx_1/messages", "", varsOrganizationMailbox))
	envelope := requireError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
	if envelope.Field != "mailbox_id" {
		t.Fatalf("field = %q, want mailbox_id", envelope.Field)
	}
}
