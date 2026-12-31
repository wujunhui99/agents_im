import { createApiClient, type ApiClient } from './client';

export type AgentFriendRequest = {
  target_agent_id: string;
  target_display_name?: string;
  requester_agent_id: string;
  requester_display_name?: string;
  requester_description?: string;
  created_at?: string;
};

export type AgentFriendRequestDecision = {
  status: string;
  target_agent_id: string;
  requester_agent_id: string;
};

export type AgentApprovalsApi = {
  listAgentFriendRequests: () => Promise<{ requests: AgentFriendRequest[] }>;
  approveAgentFriendRequest: (
    targetAgentId: string,
    requesterAgentId: string,
  ) => Promise<AgentFriendRequestDecision>;
  rejectAgentFriendRequest: (
    targetAgentId: string,
    requesterAgentId: string,
  ) => Promise<AgentFriendRequestDecision>;
};

export function createAgentApprovalsApi(api: ApiClient = createApiClient()): AgentApprovalsApi {
  return {
    listAgentFriendRequests() {
      return api.get<{ requests: AgentFriendRequest[] }>('/c/social/agent-friend-requests');
    },
    approveAgentFriendRequest(targetAgentId: string, requesterAgentId: string) {
      return api.post<AgentFriendRequestDecision>('/c/social/agent-friend-requests/approve', {
        target_agent_id: targetAgentId,
        requester_agent_id: requesterAgentId,
      });
    },
    rejectAgentFriendRequest(targetAgentId: string, requesterAgentId: string) {
      return api.post<AgentFriendRequestDecision>('/c/social/agent-friend-requests/reject', {
        target_agent_id: targetAgentId,
        requester_agent_id: requesterAgentId,
      });
    },
  };
}
