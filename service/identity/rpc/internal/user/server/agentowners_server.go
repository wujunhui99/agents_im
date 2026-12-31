package server

import (
	"context"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/logic"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
)

// AgentOwnersServer adapts the identity user ownership logic to the local
// agentowners.v1 gRPC service registered on the identity-rpc port.
type AgentOwnersServer struct {
	svcCtx *svc.ServiceContext
	agentownersv1.UnimplementedAgentOwnersServer
}

func NewAgentOwnersServer(svcCtx *svc.ServiceContext) *AgentOwnersServer {
	return &AgentOwnersServer{svcCtx: svcCtx}
}

func (s *AgentOwnersServer) ListOwnedAgents(ctx context.Context, in *agentownersv1.ListOwnedAgentsRequest) (*agentownersv1.ListOwnedAgentsResponse, error) {
	return logic.ListOwnedAgents(ctx, s.svcCtx, in.GetOwnerUserId())
}

func (s *AgentOwnersServer) ListMyAgents(ctx context.Context, in *agentownersv1.ListMyAgentsRequest) (*agentownersv1.ListMyAgentsResponse, error) {
	return logic.ListMyAgents(ctx, s.svcCtx, in.GetAgentId())
}

func (s *AgentOwnersServer) RenameOwnedAgent(ctx context.Context, in *agentownersv1.RenameOwnedAgentRequest) (*agentownersv1.OwnedAgentResponse, error) {
	return logic.RenameOwnedAgent(ctx, s.svcCtx, in.GetOwnerUserId(), in.GetAgentId(), in.GetDisplayName())
}
