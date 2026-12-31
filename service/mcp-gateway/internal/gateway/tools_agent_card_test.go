package gateway_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func TestAgentCardToolsContract(t *testing.T) {
	env := newTestEnv(t)
	tools := env.listTools(t, "mcp:contact.read")

	get := findTool(t, tools, "get_agent_card")
	if get.Meta["agents_im/scope"] != "mcp:contact.read" || !get.Annotations.ReadOnlyHint || !get.Annotations.IdempotentHint {
		t.Fatalf("get_agent_card = %+v", get)
	}
	if !requiredFields(t, get)["target_agent_id"] || property(t, get, "target_agent_id")["type"] != "string" {
		t.Fatalf("get_agent_card schema = %+v", get.InputSchema)
	}
	if _, ok := get.InputSchema["properties"].(map[string]any)["agent_id"]; ok {
		t.Fatal("get_agent_card must use target_agent_id (mail contract forbids generic agent_id inputs)")
	}

	update := findTool(t, tools, "update_agent_card")
	if update.Meta["agents_im/scope"] != "mcp:agent.manage" || update.Annotations.ReadOnlyHint || !update.Annotations.IdempotentHint {
		t.Fatalf("update_agent_card = %+v", update)
	}
	if update.Annotations.Title != "Update agent card" || update.Annotations.DestructiveHint == nil || !*update.Annotations.DestructiveHint {
		t.Fatalf("update_agent_card annotations = %+v, want title=Update agent card destructive=true", update.Annotations)
	}
	for _, field := range []string{"display_name", "email", "description", "capabilities", "model", "avatar_media_id"} {
		property(t, update, field)
	}
	if len(requiredFields(t, update)) != 0 {
		t.Fatalf("update_agent_card requires %v, want all-optional patch", requiredFields(t, update))
	}

	list := findTool(t, tools, "list_org_agents")
	if list.Meta["agents_im/scope"] != "mcp:contact.read" || !list.Annotations.ReadOnlyHint || !list.Annotations.IdempotentHint {
		t.Fatalf("list_org_agents = %+v", list)
	}
	if len(requiredFields(t, list)) != 0 {
		t.Fatalf("list_org_agents required = %v", requiredFields(t, list))
	}
}

func TestGetAgentCardVisibilityEnforcement(t *testing.T) {
	env := newTestEnv(t)
	scopes := "mcp:contact.read"

	invalid := env.callTool(t, scopes, "get_agent_card", map[string]any{"target_agent_id": "hum_AAAAAAAAAAAAAAAAAAAAAA"})
	assertStructuredError(t, invalid, "INVALID_ARGUMENT", "target_agent_id", "agt_ public id")

	ok := env.callTool(t, scopes, "get_agent_card", map[string]any{"target_agent_id": "agt_BBBBBBBBBBBBBBBBBBBBBB"})
	if ok.IsError {
		t.Fatalf("get_agent_card = %+v", ok)
	}
	if got := ok.StructuredContent["display_name"]; got != "Peer Agent" {
		t.Fatalf("display_name = %v", got)
	}
	if env.backend.lastCardViewer != testAgentID || env.backend.lastCardTarget != "agt_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("viewer/target = %q/%q", env.backend.lastCardViewer, env.backend.lastCardTarget)
	}

	env.backend.agentCardErr = apperror.NotFound("agent not found")
	denied := env.callTool(t, scopes, "get_agent_card", map[string]any{"target_agent_id": "agt_BBBBBBBBBBBBBBBBBBBBBB"})
	assertStructuredError(t, denied, "NOT_FOUND", "", "agent not found")

	// Other scopes are denied at the guard layer (HTTP 403).
	rec, _ := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/call", map[string]any{
		"name": "get_agent_card", "arguments": map[string]any{"target_agent_id": "agt_BBBBBBBBBBBBBBBBBBBBBB"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("get_agent_card without mcp:contact.read status = %d, want 403", rec.Code)
	}
}

func TestUpdateAgentCardValidatesAndForwardsPatch(t *testing.T) {
	env := newTestEnv(t)
	scopes := "mcp:agent.manage"

	empty := env.callTool(t, scopes, "update_agent_card", map[string]any{})
	assertStructuredError(t, empty, "INVALID_ARGUMENT", "", "at least one card field")

	long := env.callTool(t, scopes, "update_agent_card", map[string]any{"description": strings.Repeat("x", 501)})
	assertStructuredError(t, long, "INVALID_ARGUMENT", "description", "500")

	badCaps := env.callTool(t, scopes, "update_agent_card", map[string]any{"capabilities": []string{"ok", " "}})
	assertStructuredError(t, badCaps, "INVALID_ARGUMENT", "capabilities", "empty")

	result := env.callTool(t, scopes, "update_agent_card", map[string]any{
		"display_name": "  New Name  ",
		"email":        "  agent@example.test  ",
		"description":  "  New intro ",
		"capabilities": []string{"code", "review", "code"},
		"model":        "deepseek-x",
	})
	if result.IsError {
		t.Fatalf("update_agent_card = %+v", result)
	}
	if got := result.StructuredContent["display_name"]; got != "New Name" {
		t.Fatalf("display_name = %v", got)
	}
	patch := env.backend.lastCardPatch
	if patch.DisplayName == nil || *patch.DisplayName != "New Name" ||
		patch.Email == nil || *patch.Email != "agent@example.test" ||
		patch.Description == nil || *patch.Description != "New intro" ||
		patch.Model == nil || *patch.Model != "deepseek-x" ||
		patch.Capabilities == nil || len(*patch.Capabilities) != 2 {
		t.Fatalf("patch = %+v", patch)
	}

	// update_agent_card requires mcp:agent.manage.
	rec, _ := env.mcpCall(t, env.accessToken(t, "mcp:contact.read"), "tools/call", map[string]any{
		"name": "update_agent_card", "arguments": map[string]any{"display_name": "Hack"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("update_agent_card without mcp:agent.manage status = %d, want 403", rec.Code)
	}
}

func TestListOrgAgentsReturnsCardsAndOrgIds(t *testing.T) {
	env := newTestEnv(t)
	env.backend.orgAgents = []backend.OrgAgent{{
		Card: backend.AgentCard{
			AgentID:      "agt_BBBBBBBBBBBBBBBBBBBBBB",
			DisplayName:  "Org Peer",
			Description:  "Helps with ops",
			Capabilities: []string{"ops"},
			Visibility:   "organization",
		},
		OrgIDs: []string{"org_AAAAAAAAAAAAAAAAAAAAAA"},
	}}
	result := env.callTool(t, "mcp:contact.read", "list_org_agents", map[string]any{})
	if result.IsError {
		t.Fatalf("list_org_agents = %+v", result)
	}
	if env.backend.lastOrgAgentsAgent != testAgentID {
		t.Fatalf("caller = %q", env.backend.lastOrgAgentsAgent)
	}
	agents, ok := result.StructuredContent["agents"].([]any)
	if !ok || len(agents) != 1 {
		t.Fatalf("agents = %+v", result.StructuredContent)
	}
	first, _ := agents[0].(map[string]any)
	card, _ := first["card"].(map[string]any)
	if card["display_name"] != "Org Peer" {
		t.Fatalf("card = %+v", card)
	}
	orgIDs, _ := first["org_ids"].([]any)
	if len(orgIDs) != 1 || orgIDs[0] != "org_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("org_ids = %+v", first["org_ids"])
	}
}
