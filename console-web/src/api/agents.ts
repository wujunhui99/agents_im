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

export type MailMessageSummary = {
  id: string;
  from: string;
  from_name?: string;
  to?: string[];
  subject?: string;
  snippet?: string;
  received_at?: string;
  is_read?: boolean;
  has_attachments?: boolean;
};

export type MailAttachment = {
  filename?: string;
  content_type?: string;
  size?: number;
};

export type MailMessage = {
  id: string;
  from: string;
  from_name?: string;
  to?: string[];
  cc?: string[];
  subject?: string;
  text_body?: string;
  html_body?: string;
  received_at?: string;
  is_read?: boolean;
  attachments?: MailAttachment[];
};

export type MailMessagePage = {
  messages?: MailMessageSummary[];
  next_cursor?: string;
};

export type ListMailMessagesParams = {
  limit?: number;
  cursor?: string;
  unreadOnly?: boolean;
};

export type MailApi = {
  listAgents: () => Promise<MailAgentsResponse>;
  getAgentSummary: (agentId: string) => Promise<MailAgentSummaryResponse>;
  listMessages: (
    agentId: string,
    mailboxId: string,
    params?: ListMailMessagesParams,
  ) => Promise<MailMessagePage>;
  readMessage: (agentId: string, mailboxId: string, messageId: string) => Promise<{ message: MailMessage }>;
};

function mailboxMessagesPath(agentId: string, mailboxId: string) {
  return `/c/mailbox/agents/${encodeURIComponent(agentId)}/mailboxes/${encodeURIComponent(mailboxId)}/messages`;
}

function messagesQuery(params: ListMailMessagesParams) {
  const query = new URLSearchParams();
  query.set('limit', String(params.limit ?? 20));
  if (params.cursor) {
    query.set('cursor', params.cursor);
  }
  if (params.unreadOnly) {
    query.set('unread_only', 'true');
  }
  return query.toString();
}

export function createMailApi(api: ApiClient = createApiClient()): MailApi {
  return {
    listAgents() {
      return api.get<MailAgentsResponse>('/c/mailbox/agents');
    },
    getAgentSummary(agentId: string) {
      return api.get<MailAgentSummaryResponse>(`/c/mailbox/agents/${encodeURIComponent(agentId)}/summary`);
    },
    listMessages(agentId, mailboxId, params = {}) {
      return api.get<MailMessagePage>(`${mailboxMessagesPath(agentId, mailboxId)}?${messagesQuery(params)}`);
    },
    readMessage(agentId, mailboxId, messageId) {
      return api.get<{ message: MailMessage }>(
        `${mailboxMessagesPath(agentId, mailboxId)}/${encodeURIComponent(messageId)}`,
      );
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