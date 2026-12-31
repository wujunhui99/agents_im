package server

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/logic"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
)

// AgentSocialServer adapts the local P1 social/org/card logic to the
// agentsocial.v1 gRPC service registered on the social-rpc port.
type AgentSocialServer struct {
	svcCtx *svc.ServiceContext
	agentsocialv1.UnimplementedAgentSocialServer
}

func NewAgentSocialServer(svcCtx *svc.ServiceContext) *AgentSocialServer {
	return &AgentSocialServer{svcCtx: svcCtx}
}

func (s *AgentSocialServer) ListPendingAgentFriendRequests(ctx context.Context, in *agentsocialv1.ListPendingAgentFriendRequestsRequest) (*agentsocialv1.ListPendingAgentFriendRequestsResponse, error) {
	resp, err := logic.ListPendingAgentFriendRequests(ctx, s.svcCtx, in.GetOwnerAccountId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) DecideAgentFriendRequest(ctx context.Context, in *agentsocialv1.DecideAgentFriendRequestRequest) (*agentsocialv1.DecideAgentFriendRequestResponse, error) {
	resp, err := logic.DecideAgentFriendRequest(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) GetOrganizationAgentPolicy(ctx context.Context, in *agentsocialv1.GetOrganizationAgentPolicyRequest) (*agentsocialv1.OrganizationAgentPolicyResponse, error) {
	resp, err := logic.GetOrganizationAgentPolicy(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) UpdateOrganizationAgentPolicy(ctx context.Context, in *agentsocialv1.UpdateOrganizationAgentPolicyRequest) (*agentsocialv1.OrganizationAgentPolicyResponse, error) {
	resp, err := logic.UpdateOrganizationAgentPolicy(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) ListOrganizationAgents(ctx context.Context, in *agentsocialv1.ListOrganizationAgentsRequest) (*agentsocialv1.ListOrganizationAgentsResponse, error) {
	resp, err := logic.ListOrganizationAgents(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) ListDiscoverableAgents(ctx context.Context, in *agentsocialv1.ListDiscoverableAgentsRequest) (*agentsocialv1.ListDiscoverableAgentsResponse, error) {
	resp, err := logic.ListDiscoverableAgents(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

func (s *AgentSocialServer) CanViewAgentCard(ctx context.Context, in *agentsocialv1.CanViewAgentCardRequest) (*agentsocialv1.CanViewAgentCardResponse, error) {
	resp, err := logic.CanViewAgentCard(ctx, s.svcCtx, in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
