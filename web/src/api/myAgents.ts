import { createApiClient, type ApiClient } from './client';

export type OwnedAgent = {
  agent_id: string;
  display_name: string;
  name?: string;
  description?: string;
  capabilities: string[];
  model?: string;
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

export type MyAgentsApi = {
  listMyAgents: () => Promise<MyAgentsResponse>;
  renameAgent: (agentId: string, displayName: string) => Promise<{ agent: OwnedAgent }>;
};

export function createMyAgentsApi(api: ApiClient = createApiClient()): MyAgentsApi {
  return {
    listMyAgents() {
      return api.get<MyAgentsResponse>('/me/agents');
    },
    renameAgent(agentId: string, displayName: string) {
      return api.patch<{ agent: OwnedAgent }>(`/me/agents/${encodeURIComponent(agentId)}`, {
        display_name: displayName,
      });
    },
  };
}
