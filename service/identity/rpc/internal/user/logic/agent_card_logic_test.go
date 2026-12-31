package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestUpdateOwnedAgentCardFieldsAndVisibility(t *testing.T) {
	ctx := context.Background()
	svcCtx, owners := newOwnershipTestContext(t)
	desc := "  Updated intro  "
	caps := &agentownersv1.CapabilitiesUpdate{Values: []string{"code", "review", "code"}}
	model := "deepseek-x"
	vis := "organization"
	resp, err := UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId:  "usr_owner",
		AgentId:      "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Description:  &desc,
		Capabilities: caps,
		Model:        &model,
		Visibility:   &vis,
	})
	if err != nil {
		t.Fatalf("UpdateOwnedAgent: %v", err)
	}
	agent := resp.GetAgent()
	if agent.GetDescription() != "Updated intro" || agent.GetModel() != "deepseek-x" || agent.GetVisibility() != "organization" {
		t.Fatalf("updated agent = %+v", agent)
	}
	if len(agent.GetCapabilities()) != 2 || agent.GetCapabilities()[0] != "code" || agent.GetCapabilities()[1] != "review" {
		t.Fatalf("capabilities = %+v", agent.GetCapabilities())
	}
	if owners.agents["agent1"].Description != "Updated intro" || owners.agents["agent1"].Visibility != "organization" {
		t.Fatalf("stored agent = %+v", owners.agents["agent1"])
	}

	// Non-owned Agent cannot be edited (NOT_FOUND, no ownership oracle).
	_, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     "agt_CCCCCCCCCCCCCCCCCCCCCC",
		Description: &desc,
	})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("non-owned update code = %v, want NotFound", status.Code(err))
	}
	if _, ok := owners.agents["agent3"]; !ok || owners.agents["agent3"].Description != "" {
		t.Fatalf("non-owned agent was modified: %+v", owners.agents["agent3"])
	}

	// Invalid visibility and empty patches are rejected.
	badVis := "public"
	_, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Visibility:  &badVis,
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid visibility code = %v, want InvalidArgument", status.Code(err))
	}
	_, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     "agt_AAAAAAAAAAAAAAAAAAAAAA",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty patch code = %v, want InvalidArgument", status.Code(err))
	}

	// Clearing description/model/avatar/capabilities is allowed.
	empty := ""
	emptyCaps := &agentownersv1.CapabilitiesUpdate{Values: []string{}}
	resp, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId:   "usr_owner",
		AgentId:       "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Description:   &empty,
		Capabilities:  emptyCaps,
		Model:         &empty,
		AvatarMediaId: &empty,
	})
	if err != nil {
		t.Fatalf("clear card fields: %v", err)
	}
	if resp.GetAgent().GetDescription() != "" || resp.GetAgent().GetModel() != "" ||
		resp.GetAgent().GetAvatarMediaId() != "" || len(resp.GetAgent().GetCapabilities()) != 0 {
		t.Fatalf("cleared agent = %+v", resp.GetAgent())
	}
}

func TestUpdateMyAgentCardEditsSelfWithoutVisibility(t *testing.T) {
	ctx := context.Background()
	svcCtx, owners := newOwnershipTestContext(t)
	name := "Renamed By Self"
	desc := "Self intro"
	model := "self-model"
	resp, err := UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{
		AgentId:     "agt_AAAAAAAAAAAAAAAAAAAAAA",
		DisplayName: &name,
		Description: &desc,
		Model:       &model,
	})
	if err != nil {
		t.Fatalf("UpdateMyAgentCard: %v", err)
	}
	card := resp.GetAgent()
	if card.GetDisplayName() != "Renamed By Self" || card.GetDescription() != "Self intro" || card.GetOwnerUserId() == "" {
		t.Fatalf("card = %+v", card)
	}
	if card.GetVisibility() != "owner_only" {
		t.Fatalf("self edit changed visibility to %q", card.GetVisibility())
	}
	if owners.agents["agent1"].DisplayName != "Renamed By Self" {
		t.Fatalf("stored = %+v", owners.agents["agent1"])
	}

	long := strings.Repeat("x", 501)
	_, err = UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{AgentId: "agt_AAAAAAAAAAAAAAAAAAAAAA", Description: &long})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("long description code = %v, want InvalidArgument", status.Code(err))
	}
	_, err = UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{AgentId: "agt_AAAAAAAAAAAAAAAAAAAAAA"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty self patch code = %v, want InvalidArgument", status.Code(err))
	}
	_, err = UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{AgentId: "hum_missing", Description: &desc})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("unknown agent code = %v, want NotFound", status.Code(err))
	}
}

func TestGetAgentCardsReturnsOnlyAgents(t *testing.T) {
	ctx := context.Background()
	svcCtx, _ := newOwnershipTestContext(t)
	resp, err := GetAgentCards(ctx, svcCtx, []string{"agt_AAAAAAAAAAAAAAAAAAAAAA", "agent2", "missing"})
	if err != nil {
		t.Fatalf("GetAgentCards: %v", err)
	}
	if len(resp.GetAgents()) != 2 {
		t.Fatalf("cards = %+v, want 2", resp.GetAgents())
	}
	ids := map[string]bool{}
	for _, card := range resp.GetAgents() {
		ids[card.GetAgentId()] = true
	}
	if !ids["agt_AAAAAAAAAAAAAAAAAAAAAA"] || !ids["agt_BBBBBBBBBBBBBBBBBBBBBB"] {
		t.Fatalf("card ids = %+v", ids)
	}
}
