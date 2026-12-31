package user

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"google.golang.org/grpc"
)

type recordingAgentOwners struct {
	listReq    *agentownersv1.ListOwnedAgentsRequest
	listResp   *agentownersv1.ListOwnedAgentsResponse
	renameReq  *agentownersv1.RenameOwnedAgentRequest
	renameResp *agentownersv1.OwnedAgentResponse
	updateReq  *agentownersv1.UpdateOwnedAgentRequest
	updateResp *agentownersv1.OwnedAgentResponse
	err        error
}

func (r *recordingAgentOwners) ListOwnedAgents(_ context.Context, in *agentownersv1.ListOwnedAgentsRequest, _ ...grpc.CallOption) (*agentownersv1.ListOwnedAgentsResponse, error) {
	r.listReq = in
	return r.listResp, r.err
}

func (r *recordingAgentOwners) ListMyAgents(_ context.Context, _ *agentownersv1.ListMyAgentsRequest, _ ...grpc.CallOption) (*agentownersv1.ListMyAgentsResponse, error) {
	return nil, r.err
}

func (r *recordingAgentOwners) RenameOwnedAgent(_ context.Context, in *agentownersv1.RenameOwnedAgentRequest, _ ...grpc.CallOption) (*agentownersv1.OwnedAgentResponse, error) {
	r.renameReq = in
	return r.renameResp, r.err
}

func (r *recordingAgentOwners) UpdateOwnedAgent(_ context.Context, in *agentownersv1.UpdateOwnedAgentRequest, _ ...grpc.CallOption) (*agentownersv1.OwnedAgentResponse, error) {
	r.updateReq = in
	if r.updateResp != nil {
		return r.updateResp, r.err
	}
	return &agentownersv1.OwnedAgentResponse{Agent: &agentownersv1.OwnedAgent{
		AgentId:       in.GetAgentId(),
		DisplayName:   in.GetDisplayName(),
		Description:   in.GetDescription(),
		Capabilities:  in.GetCapabilities().GetValues(),
		Model:         in.GetModel(),
		AvatarMediaId: in.GetAvatarMediaId(),
		Visibility:    in.GetVisibility(),
	}}, r.err
}

func (r *recordingAgentOwners) UpdateMyAgentCard(_ context.Context, _ *agentownersv1.UpdateMyAgentCardRequest, _ ...grpc.CallOption) (*agentownersv1.AgentCardResponse, error) {
	return nil, r.err
}

func (r *recordingAgentOwners) GetAgentCards(_ context.Context, _ *agentownersv1.GetAgentCardsRequest, _ ...grpc.CallOption) (*agentownersv1.GetAgentCardsResponse, error) {
	return &agentownersv1.GetAgentCardsResponse{}, r.err
}

func TestListMyAgentsUsesAuthenticatedOwnerAndQuota(t *testing.T) {
	client := &recordingAgentOwners{
		listResp: &agentownersv1.ListOwnedAgentsResponse{
			OwnerUserId: "hum_AAAAAAAAAAAAAAAAAAAAAA",
			QuotaUsed:   2,
			QuotaLimit:  3,
			Agents: []*agentownersv1.OwnedAgent{
				{AgentId: "agt_AAAAAAAAAAAAAAAAAAAAAA", DisplayName: "DeepSeek Code", Description: "Coding", Capabilities: []string{"code"}},
				{AgentId: "agt_BBBBBBBBBBBBBBBBBBBBBB", DisplayName: "Codex CLI"},
			},
		},
	}
	svcCtx := &svc.ServiceContext{AgentOwners: client}
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, "usr_1")
	resp, err := NewListMyAgentsLogic(ctx, svcCtx).ListMyAgents(&types.ListMyAgentsReq{})
	if err != nil {
		t.Fatalf("ListMyAgents: %v", err)
	}
	if client.listReq.GetOwnerUserId() != "usr_1" {
		t.Fatalf("owner forwarded = %q, want authenticated usr_1", client.listReq.GetOwnerUserId())
	}
	if resp.Data.Quota.Used != 2 || resp.Data.Quota.Limit != 3 || resp.Data.Quota.Remaining != 1 {
		t.Fatalf("quota = %+v", resp.Data.Quota)
	}
	if len(resp.Data.Agents) != 2 || resp.Data.Agents[0].AgentID != "agt_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("agents = %+v", resp.Data.Agents)
	}
	if resp.Data.Agents[1].Capabilities == nil {
		t.Fatal("capabilities must serialize as [] not null")
	}
}

func TestListMyAgentsClampsOverQuotaRemaining(t *testing.T) {
	client := &recordingAgentOwners{
		listResp: &agentownersv1.ListOwnedAgentsResponse{QuotaUsed: 5, QuotaLimit: 3},
	}
	svcCtx := &svc.ServiceContext{AgentOwners: client}
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, "usr_1")
	resp, err := NewListMyAgentsLogic(ctx, svcCtx).ListMyAgents(&types.ListMyAgentsReq{})
	if err != nil {
		t.Fatalf("ListMyAgents: %v", err)
	}
	if resp.Data.Quota.Used != 5 || resp.Data.Quota.Remaining != 0 {
		t.Fatalf("grandfathered quota = %+v", resp.Data.Quota)
	}
}

func TestRenameMyAgentValidatesAndForwardsAuthenticatedOwner(t *testing.T) {
	client := &recordingAgentOwners{
		renameResp: &agentownersv1.OwnedAgentResponse{
			Agent: &agentownersv1.OwnedAgent{AgentId: "agt_AAAAAAAAAAAAAAAAAAAAAA", DisplayName: "Renamed"},
		},
	}
	svcCtx := &svc.ServiceContext{AgentOwners: client}
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, "usr_1")

	resp, err := NewRenameMyAgentLogic(ctx, svcCtx).RenameMyAgent(&types.RenameMyAgentReq{
		AgentID: "agt_AAAAAAAAAAAAAAAAAAAAAA", DisplayName: "  Renamed  ",
	})
	if err != nil {
		t.Fatalf("RenameMyAgent: %v", err)
	}
	if client.renameReq.GetOwnerUserId() != "usr_1" || client.renameReq.GetAgentId() != "agt_AAAAAAAAAAAAAAAAAAAAAA" || client.renameReq.GetDisplayName() != "Renamed" {
		t.Fatalf("rename forwarded = %+v", client.renameReq)
	}
	if resp.Data.Agent.DisplayName != "Renamed" {
		t.Fatalf("rename response = %+v", resp.Data.Agent)
	}

	_, err = NewRenameMyAgentLogic(ctx, svcCtx).RenameMyAgent(&types.RenameMyAgentReq{
		AgentID: "agt_AAAAAAAAAAAAAAAAAAAAAA", DisplayName: "   ",
	})
	if err == nil || !strings.Contains(err.Error(), "display_name") {
		t.Fatalf("empty display name error = %v", err)
	}
}

func TestUpdateMyAgentCardForwardsOwnerCardAndVisibility(t *testing.T) {
	client := &recordingAgentOwners{}
	svcCtx := &svc.ServiceContext{AgentOwners: client}
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, "usr_1")
	resp, err := NewUpdateMyAgentCardLogic(ctx, svcCtx).UpdateMyAgentCard(&types.UpdateMyAgentCardReq{
		AgentID:       "agt_AAAAAAAAAAAAAAAAAAAAAA",
		DisplayName:   "  Card Name ",
		Description:   " Intro ",
		Capabilities:  []string{"code", "review"},
		Model:         "deepseek-x",
		AvatarMediaID: "med_AAAAAAAAAAAAAAAAAAAAAA",
		Visibility:    "organization",
	})
	if err != nil {
		t.Fatalf("UpdateMyAgentCard: %v", err)
	}
	req := client.updateReq
	if req.GetOwnerUserId() != "usr_1" || req.GetAgentId() != "agt_AAAAAAAAAAAAAAAAAAAAAA" || req.GetVisibility() != "organization" {
		t.Fatalf("update forwarded = %+v", req)
	}
	if req.GetDescription() != " Intro " || req.GetModel() != "deepseek-x" || req.GetAvatarMediaId() != "med_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("card fields forwarded = %+v", req)
	}
	if got := req.GetCapabilities().GetValues(); len(got) != 2 || got[1] != "review" {
		t.Fatalf("capabilities forwarded = %+v", got)
	}
	if resp.Data.Agent.Visibility != "organization" || resp.Data.Agent.Model != "deepseek-x" {
		t.Fatalf("response agent = %+v", resp.Data.Agent)
	}

	_, err = NewUpdateMyAgentCardLogic(ctx, svcCtx).UpdateMyAgentCard(&types.UpdateMyAgentCardReq{AgentID: "  "})
	if err == nil || !strings.Contains(err.Error(), "agent_id") {
		t.Fatalf("empty agent id error = %v", err)
	}
}
