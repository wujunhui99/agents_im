import { createApiClient, type ApiClient } from './client';

export type AgentVisibility = 'owner_only' | 'organization';

export type OwnedAgent = {
  agent_id: string;
  display_name: string;
  name?: string;
  email?: string;
  description?: string;
  capabilities: string[];
  model?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  visibility?: AgentVisibility | string;
  created_at?: string;
  updated_at?: string;
};

export type MyAgentsQuota = {
  used: number;
  limit: number;
  remaining: number;
};

export type MyAgentsResponse = {
  agents: OwnedAgent[];
  quota: MyAgentsQuota;
};

export type UpdateAgentCardInput = {
  display_name: string;
  description: string;
  capabilities: string[];
  model: string;
  avatar_media_id?: string;
  visibility: AgentVisibility;
  email?: string;
};

export type MyAgentsApi = {
  listMyAgents: () => Promise<MyAgentsResponse>;
  renameAgent: (agentId: string, displayName: string) => Promise<{ agent: OwnedAgent }>;
  updateAgentCard: (agentId: string, input: UpdateAgentCardInput) => Promise<{ agent: OwnedAgent }>;
};

export function createMyAgentsApi(api: ApiClient = createApiClient()): MyAgentsApi {
  return {
    listMyAgents() {
      return api.get<MyAgentsResponse>('/c/auth/me/agents');
    },
    renameAgent(agentId: string, displayName: string) {
      return api.patch<{ agent: OwnedAgent }>(`/c/auth/me/agents/${encodeURIComponent(agentId)}`, {
        display_name: displayName,
      });
    },
    updateAgentCard(agentId: string, input: UpdateAgentCardInput) {
      return api.put<{ agent: OwnedAgent }>(`/c/auth/me/agents/${encodeURIComponent(agentId)}/card`, input);
    },
  };
}
