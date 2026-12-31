import { createApiClient, type ApiClient } from './client';

export type MailAgent = {
  agent_id: string;
  email?: string;
  display_name?: string;
  name?: string;
  is_primary?: boolean;
  primary?: boolean;
};

export type MailAgentsResponse = {
  agents?: MailAgent[];
};

export type MailMailbox = {
  id?: string;
  address?: string;
  prefix?: string;
  domain?: string;
  status?: string;
  is_primary?: boolean;
  is_free?: boolean;
  created_at?: string;
};

export type MailQuota = {
  base_quantity?: number;
  purchased_quantity?: number;
  used_quantity?: number;
  available_quantity?: number;
  claim_capacity?: number;
  service_capacity?: number;
  over_quota?: number;
};

export type MailAgentSummaryResponse = {
  mailboxes?: MailMailbox[];
  quota?: MailQuota | null;
};

export type MailApi = {
  listAgents: () => Promise<MailAgentsResponse>;
  getAgentSummary: (agentId: string) => Promise<MailAgentSummaryResponse>;
};

export function createMailApi(api: ApiClient = createApiClient()): MailApi {
  return {
    listAgents() {
      return api.get<MailAgentsResponse>('/c/mailbox/agents');
    },
    getAgentSummary(agentId: string) {
      return api.get<MailAgentSummaryResponse>(`/c/mailbox/agents/${encodeURIComponent(agentId)}/summary`);
    },
  };
}

export function selectPairedAgent(agents: readonly MailAgent[] | undefined | null): MailAgent | null {
  const list = Array.isArray(agents) ? agents : [];
  const valid = list.filter(
    (agent): agent is MailAgent => typeof agent?.agent_id === 'string' && agent.agent_id.trim() !== '',
  );
  if (valid.length === 0) {
    return null;
  }
  const primary = valid.find((agent) => agent.is_primary === true || agent.primary === true);
  const chosen = primary ?? valid[0];
  return { ...chosen, agent_id: chosen.agent_id.trim() };
}