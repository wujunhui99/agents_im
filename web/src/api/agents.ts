import { createApiClient, type ApiClient } from './client';
import type {
  ConversationSeqsResponse,
  MarkReadRequest,
  MarkReadResponse,
  MessageApi,
  PullMessagesResponse,
  SendMessageRequest,
  SendMessageResponse,
} from './messages';

/**
 * One explicitly owned Agent identity as returned by GET /c/mailbox/agents.
 * The optional primary flags keep selection deterministic when a human owns
 * more than one Agent.
 */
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

/** Main-site owned-Agent response from GET /me/paired-agent (legacy path name). */
export type PairedAgentResponse = {
  agent?: MailAgent | null;
};

export type PairedAgentApi = {
  getPairedAgent: () => Promise<MailAgent | null>;
};

/** Main-site owned-Agent lookup; independent of the mail-web BFF URI. */
export function createPairedAgentApi(api: ApiClient = createApiClient()): PairedAgentApi {
  return {
    async getPairedAgent() {
      const response = await api.get<PairedAgentResponse>('/c/messages/paired-agent');
      return selectPairedAgent(response?.agent ? [response.agent] : []);
    },
  };
}

/** One Agent mailbox as returned inside GET /c/mailbox/agents/{agent_id}/summary. */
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

/** Deterministic owned Agent choice: prefer a primary flag, else the first valid entry. */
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

export function agentDisplayName(agent: MailAgent): string {
  return agent.display_name?.trim() || agent.name?.trim() || agent.email?.trim() || agent.agent_id;
}

/**
 * Agent-mode message surface. Responses mirror the human /conversations and
 * /messages shape, but every path lives under /agent/... and the human token
 * identifies the caller; the server resolves the human's owned Agent as sender.
 */
export function createAgentMessageApi(api: ApiClient = createApiClient()): MessageApi {
  return {
    sendMessage(request: SendMessageRequest) {
      return api.post<SendMessageResponse>('/agent/messages', request);
    },
    getConversationSeqs(conversationIds: string[] = []) {
      const params = new URLSearchParams();
      if (conversationIds.length > 0) {
        params.set('conversationIds', conversationIds.join(','));
      }
      const query = params.toString();
      return api.get<ConversationSeqsResponse>(
        `/agent/messages/conversations/seqs${query ? `?${query}` : ''}`,
      );
    },
    pullMessages(conversationId, request) {
      const params = new URLSearchParams();
      params.set('fromSeq', String(request.fromSeq));
      params.set('limit', String(request.limit ?? 50));
      params.set('order', request.order ?? 'asc');
      if (request.toSeq !== undefined) {
        params.set('toSeq', String(request.toSeq));
      }
      return api.get<PullMessagesResponse>(
        `/agent/messages/conversations/${encodeURIComponent(conversationId)}/messages?${params.toString()}`,
      );
    },
    markRead(conversationId, request: MarkReadRequest) {
      return api.post<MarkReadResponse>(
        `/agent/messages/conversations/${encodeURIComponent(conversationId)}/read`,
        request,
      );
    },
  };
}
