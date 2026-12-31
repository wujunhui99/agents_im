package logic

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeAgentOwners struct {
	owners    map[string]string // agent internal -> owner internal
	agents    map[string]*model.OwnedAgentProfile
	humans    map[string]string // ref -> internal
	renamed   map[string]string // agent internal -> display name
	paidSeats map[string]int    // owner internal -> active paid Agent seats
}

func newFakeAgentOwners() *fakeAgentOwners {
	return &fakeAgentOwners{
		owners:    map[string]string{},
		agents:    map[string]*model.OwnedAgentProfile{},
		humans:    map[string]string{},
		renamed:   map[string]string{},
		paidSeats: map[string]int{},
	}
}

func (f *fakeAgentOwners) WithSession(sqlx.Session) model.AgentOwnersModel { return f }

func (f *fakeAgentOwners) FindOwnerAccount(_ context.Context, ref string) (string, string, error) {
	if id, ok := f.humans[ref]; ok {
		return id, "hum_" + id, nil
	}
	return "", "", model.ErrNotFound
}

func (f *fakeAgentOwners) FindAgentOwner(_ context.Context, ref string) (*model.AgentOwnerRecord, error) {
	for id, agent := range f.agents {
		if id == ref || agent.PublicID == ref {
			return &model.AgentOwnerRecord{
				AgentAccountID: id,
				AgentPublicID:  agent.PublicID,
				OwnerAccountID: f.owners[id],
				OwnerPublicID:  "hum_" + f.owners[id],
			}, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeAgentOwners) FindAgentProfile(_ context.Context, ref string) (*model.OwnedAgentProfile, error) {
	for id, agent := range f.agents {
		if id == ref || agent.PublicID == ref {
			copied := *agent
			if owner := f.owners[id]; owner != "" {
				copied.OwnerID = owner
				copied.OwnerPublicID = "hum_" + owner
			}
			return &copied, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeAgentOwners) ListOwnedAgents(_ context.Context, ownerAccountID string) ([]*model.OwnedAgentProfile, error) {
	var out []*model.OwnedAgentProfile
	for id, agent := range f.agents {
		if f.owners[id] == ownerAccountID {
			copied := *agent
			out = append(out, &copied)
		}
	}
	return out, nil
}

func (f *fakeAgentOwners) CountOwnedAgents(_ context.Context, ownerAccountID string) (int, error) {
	count := 0
	for id := range f.agents {
		if f.owners[id] == ownerAccountID {
			count++
		}
	}
	return count, nil
}

func (f *fakeAgentOwners) ActivePaidAgentSeats(_ context.Context, ownerAccountID string, _ time.Time) (int, error) {
	return f.paidSeats[ownerAccountID], nil
}

func (f *fakeAgentOwners) FindOwnedAgent(_ context.Context, ownerAccountID, agentRef string) (*model.OwnedAgentProfile, error) {
	for id, agent := range f.agents {
		if (id == agentRef || agent.PublicID == agentRef) && f.owners[id] == ownerAccountID {
			copied := *agent
			return &copied, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeAgentOwners) RenameOwnedAgent(_ context.Context, ownerAccountID, agentAccountID, displayName string) error {
	if f.owners[agentAccountID] != ownerAccountID {
		return model.ErrNotFound
	}
	f.renamed[agentAccountID] = displayName
	f.agents[agentAccountID].DisplayName = displayName
	f.agents[agentAccountID].Name = displayName
	return nil
}

func (f *fakeAgentOwners) GetAgentCards(_ context.Context, refs []string) ([]*model.OwnedAgentProfile, error) {
	var out []*model.OwnedAgentProfile
	seen := map[string]struct{}{}
	for _, ref := range refs {
		for id, agent := range f.agents {
			if id == ref || agent.PublicID == ref {
				if _, dup := seen[id]; dup {
					break
				}
				seen[id] = struct{}{}
				copied := *agent
				if owner := f.owners[id]; owner != "" {
					copied.OwnerID = owner
					copied.OwnerPublicID = "hum_" + owner
				}
				out = append(out, &copied)
				break
			}
		}
	}
	return out, nil
}

func (f *fakeAgentOwners) UpdateAgentCard(_ context.Context, agentAccountID, ownerAccountID string, patch model.AgentCardPatch) error {
	agent, ok := f.agents[agentAccountID]
	if !ok || agent.AccountID == "" {
		return model.ErrNotFound
	}
	if ownerAccountID != "" && f.owners[agentAccountID] != ownerAccountID {
		return model.ErrNotFound
	}
	if patch.DisplayName != nil {
		agent.DisplayName = *patch.DisplayName
		agent.Name = *patch.DisplayName
	}
	if patch.Description != nil {
		agent.Description = *patch.Description
	}
	if patch.Capabilities != nil {
		agent.Capabilities = append([]string(nil), (*patch.Capabilities)...)
	}
	if patch.Model != nil {
		agent.Model = *patch.Model
	}
	if patch.AvatarMediaID != nil {
		if *patch.AvatarMediaID == 0 {
			agent.AvatarMediaID = ""
		} else {
			agent.AvatarMediaID = strconv.FormatInt(*patch.AvatarMediaID, 10)
		}
	}
	if patch.AvatarURL != nil {
		agent.AvatarURL = *patch.AvatarURL
	}
	if patch.Visibility != nil {
		agent.Visibility = *patch.Visibility
	}
	if patch.Email != nil {
		if agent.Email != "" {
			return model.ErrEmailAlreadySet
		}
		agent.Email = *patch.Email
	}
	return nil
}

func newOwnershipTestContext(t *testing.T) (*svc.ServiceContext, *fakeAgentOwners) {
	t.Helper()
	owners := newFakeAgentOwners()
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	owners.humans["usr_owner"] = "owner1"
	owners.humans["hum_owner1"] = "owner1"
	owners.agents["agent1"] = &model.OwnedAgentProfile{
		AccountID: "agent1", PublicID: "agt_AAAAAAAAAAAAAAAAAAAAAA",
		DisplayName: "DeepSeek Code", Description: "Coding", Capabilities: []string{"code"},
		CreatedAt: now, UpdatedAt: now,
	}
	owners.agents["agent2"] = &model.OwnedAgentProfile{
		AccountID: "agent2", PublicID: "agt_BBBBBBBBBBBBBBBBBBBBBB",
		DisplayName: "Codex CLI", Capabilities: []string{}, CreatedAt: now, UpdatedAt: now,
	}
	owners.agents["agent3"] = &model.OwnedAgentProfile{
		AccountID: "agent3", PublicID: "agt_CCCCCCCCCCCCCCCCCCCCCC",
		DisplayName: "Standalone", Capabilities: []string{}, CreatedAt: now, UpdatedAt: now,
	}
	owners.owners["agent1"] = "owner1"
	owners.owners["agent2"] = "owner1"
	return &svc.ServiceContext{AgentOwners: owners, AgentOwnerFreeQuota: 3}, owners
}

func TestListOwnedAgentsReturnsOwnerAgentsAndQuota(t *testing.T) {
	ctx := context.Background()
	svcCtx, _ := newOwnershipTestContext(t)
	resp, err := ListOwnedAgents(ctx, svcCtx, "usr_owner")
	if err != nil {
		t.Fatalf("ListOwnedAgents: %v", err)
	}
	if resp.GetOwnerUserId() != "hum_owner1" || resp.GetQuotaUsed() != 2 || resp.GetQuotaLimit() != 3 {
		t.Fatalf("response quota/owner = %+v", resp)
	}
	if len(resp.GetAgents()) != 2 {
		t.Fatalf("agents = %+v, want 2", resp.GetAgents())
	}
}

func TestListOwnedAndMyAgentsQuotaIncludesActivePaidSeats(t *testing.T) {
	ctx := context.Background()
	svcCtx, owners := newOwnershipTestContext(t)
	owners.paidSeats["owner1"] = 12
	owned, err := ListOwnedAgents(ctx, svcCtx, "usr_owner")
	if err != nil {
		t.Fatalf("ListOwnedAgents: %v", err)
	}
	if owned.GetQuotaLimit() != 15 || owned.GetQuotaUsed() != 2 {
		t.Fatalf("ListOwnedAgents quota = %d/%d, want limit 15 used 2", owned.GetQuotaUsed(), owned.GetQuotaLimit())
	}
	my, err := ListMyAgents(ctx, svcCtx, "agt_AAAAAAAAAAAAAAAAAAAAAA")
	if err != nil {
		t.Fatalf("ListMyAgents: %v", err)
	}
	if my.GetQuotaLimit() != 15 || my.GetQuotaUsed() != 2 {
		t.Fatalf("ListMyAgents quota = %d/%d, want limit 15 used 2", my.GetQuotaUsed(), my.GetQuotaLimit())
	}
	// Ownerless Agents keep their zero quota regardless of paid seats.
	owners.paidSeats["agent3"] = 12
	standalone, err := ListMyAgents(ctx, svcCtx, "agt_CCCCCCCCCCCCCCCCCCCCCC")
	if err != nil {
		t.Fatalf("ListMyAgents ownerless: %v", err)
	}
	if standalone.GetQuotaLimit() != 0 {
		t.Fatalf("ownerless quota limit = %d, want 0", standalone.GetQuotaLimit())
	}
}

func TestListMyAgentsIncludesSelfWithRelationAndScopesByOwner(t *testing.T) {
	ctx := context.Background()
	svcCtx, _ := newOwnershipTestContext(t)
	resp, err := ListMyAgents(ctx, svcCtx, "agt_AAAAAAAAAAAAAAAAAAAAAA")
	if err != nil {
		t.Fatalf("ListMyAgents: %v", err)
	}
	if resp.GetOwnerUserId() != "hum_owner1" || len(resp.GetAgents()) != 2 {
		t.Fatalf("response = %+v", resp)
	}
	relations := map[string]string{}
	for _, agent := range resp.GetAgents() {
		relations[agent.GetAgentId()] = agent.GetRelation()
	}
	if relations["agt_AAAAAAAAAAAAAAAAAAAAAA"] != "self" || relations["agt_BBBBBBBBBBBBBBBBBBBBBB"] != "sibling" {
		t.Fatalf("relations = %+v", relations)
	}
	if _, ok := relations["agt_CCCCCCCCCCCCCCCCCCCCCC"]; ok {
		t.Fatal("ownerless/other owner agent leaked into list_my_agents")
	}
}

func TestListMyAgentsOwnerlessReturnsOnlySelf(t *testing.T) {
	ctx := context.Background()
	svcCtx, _ := newOwnershipTestContext(t)
	resp, err := ListMyAgents(ctx, svcCtx, "agt_CCCCCCCCCCCCCCCCCCCCCC")
	if err != nil {
		t.Fatalf("ListMyAgents ownerless: %v", err)
	}
	if resp.GetOwnerUserId() != "" || resp.GetQuotaLimit() != 0 {
		t.Fatalf("ownerless response = %+v", resp)
	}
	if len(resp.GetAgents()) != 1 || resp.GetAgents()[0].GetAgentId() != "agt_CCCCCCCCCCCCCCCCCCCCCC" || resp.GetAgents()[0].GetRelation() != "self" {
		t.Fatalf("ownerless agents = %+v", resp.GetAgents())
	}
}

func TestRenameOwnedAgentEnforcesOwnershipAndValidatesName(t *testing.T) {
	ctx := context.Background()
	svcCtx, owners := newOwnershipTestContext(t)
	resp, err := RenameOwnedAgent(ctx, svcCtx, "usr_owner", "agt_AAAAAAAAAAAAAAAAAAAAAA", "  Renamed  ")
	if err != nil {
		t.Fatalf("RenameOwnedAgent: %v", err)
	}
	if resp.GetAgent().GetDisplayName() != "Renamed" || owners.renamed["agent1"] != "Renamed" {
		t.Fatalf("rename result = %+v map=%v", resp.GetAgent(), owners.renamed)
	}

	_, err = RenameOwnedAgent(ctx, svcCtx, "usr_owner", "agt_CCCCCCCCCCCCCCCCCCCCCC", "Hacked")
	if status.Code(err) != codes.NotFound {
		t.Fatalf("non-owned rename code = %v, want NotFound", status.Code(err))
	}
	if _, ok := owners.renamed["agent3"]; ok {
		t.Fatal("non-owned agent was renamed")
	}
	_, err = RenameOwnedAgent(ctx, svcCtx, "usr_owner", "agt_AAAAAAAAAAAAAAAAAAAAAA", "   ")
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty rename code = %v, want InvalidArgument", status.Code(err))
	}
	_, err = ListOwnedAgents(ctx, svcCtx, "missing-owner")
	if status.Code(err) != codes.NotFound {
		t.Fatalf("missing owner code = %v, want NotFound", status.Code(err))
	}
}

func TestUpdateOwnedAgentSetsEmailOnceAndRejectsChanges(t *testing.T) {
	ctx := context.Background()
	svcCtx, owners := newOwnershipTestContext(t)
	agentID := "agt_AAAAAAAAAAAAAAAAAAAAAA"
	email := "Agent@Example.test"
	resp, err := UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     agentID,
		Email:       &email,
	})
	if err != nil {
		t.Fatalf("set email: %v", err)
	}
	if got := resp.GetAgent().GetEmail(); got != "agent@example.test" {
		t.Fatalf("email = %q, want normalized agent@example.test", got)
	}
	changed := "other@example.test"
	_, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     agentID,
		Email:       &changed,
	})
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("change email code = %v, err = %v; want AlreadyExists", status.Code(err), err)
	}
	if got := owners.agents["agent1"].Email; got != "agent@example.test" {
		t.Fatalf("stored email = %q, want unchanged", got)
	}
	invalid := "not-an-email"
	_, err = UpdateOwnedAgent(ctx, svcCtx, &agentownersv1.UpdateOwnedAgentRequest{
		OwnerUserId: "usr_owner",
		AgentId:     "agt_BBBBBBBBBBBBBBBBBBBBBB",
		Email:       &invalid,
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid email code = %v, err = %v; want InvalidArgument", status.Code(err), err)
	}
}

func TestUpdateMyAgentCardCanSetOwnEmailOnce(t *testing.T) {
	ctx := context.Background()
	svcCtx, _ := newOwnershipTestContext(t)
	agentID := "agt_AAAAAAAAAAAAAAAAAAAAAA"
	email := "self@example.test"
	resp, err := UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{
		AgentId: agentID,
		Email:   &email,
	})
	if err != nil {
		t.Fatalf("self set email: %v", err)
	}
	if got := resp.GetAgent().GetEmail(); got != email {
		t.Fatalf("email = %q, want %q", got, email)
	}
	changed := "changed@example.test"
	_, err = UpdateMyAgentCard(ctx, svcCtx, &agentownersv1.UpdateMyAgentCardRequest{
		AgentId: agentID,
		Email:   &changed,
	})
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("self change email code = %v, err = %v; want AlreadyExists", status.Code(err), err)
	}
}
