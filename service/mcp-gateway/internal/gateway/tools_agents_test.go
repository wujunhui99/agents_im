package gateway_test

import (
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func TestListMyAgentsReturnsOwnerScopedAgentsIncludingSelf(t *testing.T) {
	env := newTestEnv(t)
	siblingID := "agt_BBBBBBBBBBBBBBBBBBBBBB"
	env.backend.myAgents = &backend.MyAgentsResult{
		OwnerUserID: "hum_FFFFFFFFFFFFFFFFFFFFFF",
		QuotaUsed:   2,
		QuotaLimit:  3,
		Agents: []backend.OwnedAgent{
			{
				AgentID:      testAgentID,
				DisplayName:  "DeepSeek Code",
				Description:  "Local coding agent",
				Capabilities: []string{"code"},
				Relation:     "self",
			},
			{
				AgentID:      siblingID,
				DisplayName:  "Codex CLI",
				Capabilities: []string{},
				Relation:     "sibling",
			},
		},
	}
	result := env.callTool(t, scope.ContactRead, "list_my_agents", map[string]any{})
	if result.IsError {
		t.Fatalf("list_my_agents failed: %s", result.text())
	}
	if env.backend.lastMyAgentsUser != testAgentID {
		t.Fatalf("list_my_agents agent = %q, want token subject %q", env.backend.lastMyAgentsUser, testAgentID)
	}
	if result.StructuredContent["owner_user_id"] != "hum_FFFFFFFFFFFFFFFFFFFFFF" {
		t.Fatalf("owner = %+v", result.StructuredContent)
	}
	quota, _ := result.StructuredContent["quota"].(map[string]any)
	if quota["used"] != float64(2) || quota["limit"] != float64(3) {
		t.Fatalf("quota = %+v", quota)
	}
	agents, _ := result.StructuredContent["agents"].([]any)
	if len(agents) != 2 {
		t.Fatalf("agents = %+v", agents)
	}
	first, _ := agents[0].(map[string]any)
	second, _ := agents[1].(map[string]any)
	if first["agent_id"] != testAgentID || first["relation"] != "self" {
		t.Fatalf("first agent = %+v", first)
	}
	if second["agent_id"] != siblingID || second["relation"] != "sibling" {
		t.Fatalf("second agent = %+v", second)
	}
}

func TestListMyAgentsPropagatesOwnershipErrors(t *testing.T) {
	env := newTestEnv(t)
	env.backend.myAgentsErr = apperror.NotFound("agent account not found")
	result := env.callTool(t, scope.ContactRead, "list_my_agents", map[string]any{})
	assertStructuredError(t, result, "NOT_FOUND", "", "agent account not found")

}
