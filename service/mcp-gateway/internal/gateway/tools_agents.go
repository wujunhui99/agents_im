package gateway

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

type agentQuotaOutput struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

type listMyAgentsOutput struct {
	Agents      []backend.OwnedAgent `json:"agents"`
	OwnerUserID string               `json:"owner_user_id,omitempty"`
	Quota       agentQuotaOutput     `json:"quota"`
}

func (s *Server) listMyAgents(ctx context.Context, _ emptyInput, session auth.Session) (listMyAgentsOutput, error) {
	if s.backend == nil {
		return listMyAgentsOutput{}, apperror.Internal("backend is not configured")
	}
	b, ok := s.backend.(backend.OwnershipBackend)
	if !ok {
		return listMyAgentsOutput{}, apperror.Internal("agent ownership backend is not configured")
	}
	result, err := b.ListMyAgents(ctx, session.AgentID)
	if err != nil {
		return listMyAgentsOutput{}, err
	}
	if result == nil {
		return listMyAgentsOutput{}, apperror.Internal("agent ownership backend returned no result")
	}
	agents := result.Agents
	if agents == nil {
		agents = []backend.OwnedAgent{}
	}
	return listMyAgentsOutput{
		Agents:      agents,
		OwnerUserID: result.OwnerUserID,
		Quota: agentQuotaOutput{
			Used:  result.QuotaUsed,
			Limit: result.QuotaLimit,
		},
	}, nil
}
