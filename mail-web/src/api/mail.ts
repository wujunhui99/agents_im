import type { ApiClient } from './client';

export type MailboxStatus = 'active' | 'read_only';

export type Mailbox = {
  id: string;
  address: string;
  prefix: string;
  domain: string;
  is_primary: boolean;
  status: MailboxStatus;
  created_at: string;
};

export type QuotaGrant = {
  grant_id: string;
  quantity: number;
  starts_at?: string;
  expires_at?: string;
  status?: string;
};

export type MailQuota = {
  base_quantity: number;
  purchased_quantity: number;
  used_quantity: number;
  available_quantity: number;
  claim_capacity: number;
  service_capacity: number;
  /** mailbox 服务返回超过容量的邮箱数量（0 表示未超额）；旧版/测试可能给布尔值。 */
  over_quota: number | boolean;
  grants?: QuotaGrant[];
};

export type MailAgent = {
  agent_id: string;
  email: string;
  display_name?: string;
};

export type MailSummary = {
  mailboxes: Mailbox[];
  quota: MailQuota;
};

export type MailMessageSummary = {
  id: string;
  from: string;
  from_name?: string;
  to: string[];
  subject: string;
  snippet: string;
  received_at: string;
  is_read: boolean;
  has_attachments: boolean;
};

export type MailAttachment = {
  filename: string;
  content_type: string;
  size: number;
};

export type MailMessage = {
  id: string;
  from: string;
  from_name?: string;
  to: string[];
  cc?: string[];
  subject: string;
  text_body?: string;
  html_body?: string;
  received_at: string;
  is_read: boolean;
  attachments?: MailAttachment[];
};

export type MailMessagePage = {
  messages: MailMessageSummary[];
  next_cursor?: string;
};

export type PlanProvider = {
  id: string;
  label: string;
  available: boolean;
};

export type MailPlans = {
  unit_price_usd: string;
  min_quantity: number;
  term_months?: number;
  currency?: string;
  providers: PlanProvider[];
  default_provider?: string;
};

export type MailOrderStatus = 'pending' | 'paid' | 'granted' | 'failed' | 'expired' | 'refunded';

export type MailOrder = {
  id: string;
  agent_id: string;
  quantity: number;
  unit_price_usd?: string;
  amount_usd: string | number;
  currency: string;
  provider: string;
  status: MailOrderStatus;
  checkout_url?: string;
  expires_at?: string;
  created_at?: string;
  paid_at?: string;
  granted_at?: string;
};

export type ClaimMailboxInput = {
  prefix: string;
  domain?: string;
};

export type MailDomains = {
  domains: string[];
  default_domain: string;
};

export type CreateOrderInput = {
  quantity: number;
  provider: string;
};

export type ListMessagesParams = {
  limit?: number;
  cursor?: string;
  unreadOnly?: boolean;
};

export function createMailApi(client: ApiClient) {
  const agentPath = (agentId: string) => `/mail/agents/${encodeURIComponent(agentId)}`;
  const mailboxPath = (agentId: string, mailboxId: string) =>
    `${agentPath(agentId)}/mailboxes/${encodeURIComponent(mailboxId)}`;

  return {
    listAgents(): Promise<{ agents: MailAgent[] }> {
      return client.get<{ agents: MailAgent[] }>('/mail/agents');
    },
    getSummary(agentId: string): Promise<MailSummary> {
      return client.get<MailSummary>(`${agentPath(agentId)}/summary`);
    },
  claimMailbox(agentId: string, input: ClaimMailboxInput): Promise<{ mailbox: Mailbox; quota: MailQuota }> {
    return client.post<{ mailbox: Mailbox; quota: MailQuota }>(
      `${agentPath(agentId)}/mailboxes`,
      input,
    );
  },
  getDomains(agentId: string): Promise<MailDomains> {
    return client.get<MailDomains>(`${agentPath(agentId)}/domains`);
  },
    listMessages(
      agentId: string,
      mailboxId: string,
      params: ListMessagesParams = {},
    ): Promise<MailMessagePage> {
      return client.get<MailMessagePage>(`${mailboxPath(agentId, mailboxId)}/messages`, {
        query: {
          limit: params.limit ?? 20,
          cursor: params.cursor,
          unread_only: params.unreadOnly ? 'true' : undefined,
        },
      });
    },
    readMessage(agentId: string, mailboxId: string, messageId: string): Promise<{ message: MailMessage }> {
      return client.get<{ message: MailMessage }>(
        `${mailboxPath(agentId, mailboxId)}/messages/${encodeURIComponent(messageId)}`,
      );
    },
    getPlans(): Promise<MailPlans> {
      return client.get<MailPlans>('/mail/plans', { auth: false });
    },
    createOrder(agentId: string, input: CreateOrderInput): Promise<{ order: MailOrder }> {
      return client.post<{ order: MailOrder }>(`${agentPath(agentId)}/orders`, input);
    },
    getOrder(orderId: string): Promise<{ order: MailOrder }> {
      return client.get<{ order: MailOrder }>(`/mail/orders/${encodeURIComponent(orderId)}`);
    },
  };
}

export type MailApi = ReturnType<typeof createMailApi>;
