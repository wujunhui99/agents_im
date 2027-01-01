import type { ApiClient } from './client';

export type MailboxStatus = 'active' | 'read_only';

export type Mailbox = {
  id: string;
  address: string;
  prefix: string;
  domain: string;
  is_primary: boolean;
  /** Owning organization public id when this mailbox is shared with an organization. */
  org_id?: string;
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
  owner_account_id?: string;
  buyer_account_id?: string;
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

export type Organization = {
  org_id: string;
  name: string;
  description?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  max_members?: number;
  member_count: number;
  current_user_role?: string;
  invite_code?: string;
  created_by?: string;
  created_at?: string;
  updated_at?: string;
  status?: string;
};

export type OrganizationMember = {
  org_id: string;
  account_id: string;
  role: string;
  status: string;
  joined_at?: string;
  display_name?: string;
  name?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  account_kind?: string;
};

export type CreateOrganizationInput = {
  name: string;
  description?: string;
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
  const mailboxPath = (mailboxId: string) =>
    `/c/mailbox/mailboxes/${encodeURIComponent(mailboxId)}`;
  const organizationPath = (orgId: string) => `/c/mailbox/organizations/${encodeURIComponent(orgId)}`;

  return {
    getSummary(): Promise<MailSummary> {
      return client.get<MailSummary>('/c/mailbox/summary');
    },
    claimMailbox(input: ClaimMailboxInput): Promise<{ mailbox: Mailbox; quota: MailQuota }> {
      return client.post<{ mailbox: Mailbox; quota: MailQuota }>('/c/mailbox/mailboxes', input);
    },
    getDomains(): Promise<MailDomains> {
      return client.get<MailDomains>('/c/mailbox/domains');
    },
    listMessages(
      mailboxId: string,
      params: ListMessagesParams = {},
    ): Promise<MailMessagePage> {
      return client.get<MailMessagePage>(`${mailboxPath(mailboxId)}/messages`, {
        query: {
          limit: params.limit ?? 20,
          cursor: params.cursor,
          unread_only: params.unreadOnly ? 'true' : undefined,
        },
      });
    },
    readMessage(mailboxId: string, messageId: string): Promise<{ message: MailMessage }> {
      return client.get<{ message: MailMessage }>(
        `${mailboxPath(mailboxId)}/messages/${encodeURIComponent(messageId)}`,
      );
    },
    listOrganizations(): Promise<{ organizations: Organization[] }> {
      return client.get<{ organizations: Organization[] }>('/c/social/organizations');
    },
    createOrganization(input: CreateOrganizationInput): Promise<Organization> {
      return client.post<Organization>('/c/social/organizations', {
        name: input.name,
        description: input.description,
      });
    },
    joinOrganization(inviteCode: string): Promise<{ member: OrganizationMember; already_member: boolean }> {
      return client.post<{ member: OrganizationMember; already_member: boolean }>('/c/social/organizations/join', {
        invite_code: inviteCode,
      });
    },
    listOrganizationMailboxes(orgId: string): Promise<{ mailboxes: Mailbox[] }> {
      return client.get<{ mailboxes: Mailbox[] }>(`${organizationPath(orgId)}/mailboxes`);
    },
    listOrganizationMessages(
      orgId: string,
      mailboxId: string,
      params: ListMessagesParams = {},
    ): Promise<MailMessagePage> {
      return client.get<MailMessagePage>(
        `${organizationPath(orgId)}/mailboxes/${encodeURIComponent(mailboxId)}/messages`,
        {
          query: {
            limit: params.limit ?? 20,
            cursor: params.cursor,
            unread_only: params.unreadOnly ? 'true' : undefined,
          },
        },
      );
    },
    readOrganizationMessage(orgId: string, mailboxId: string, messageId: string): Promise<{ message: MailMessage }> {
      return client.get<{ message: MailMessage }>(
        `${organizationPath(orgId)}/mailboxes/${encodeURIComponent(mailboxId)}/messages/${encodeURIComponent(messageId)}`,
      );
    },
    assignMailboxOrganization(mailboxId: string, orgId: string): Promise<{ mailbox: Mailbox }> {
      return client.put<{ mailbox: Mailbox }>(`${mailboxPath(mailboxId)}/organization`, {
        org_id: orgId,
      });
    },
    removeMailboxOrganization(mailboxId: string): Promise<{ mailbox: Mailbox }> {
      return client.delete<{ mailbox: Mailbox }>(`${mailboxPath(mailboxId)}/organization`);
    },
    getPlans(): Promise<MailPlans> {
      return client.get<MailPlans>('/c/mailbox/plans', { auth: false });
    },
    createOrder(input: CreateOrderInput): Promise<{ order: MailOrder }> {
      return client.post<{ order: MailOrder }>('/c/mailbox/orders', input);
    },
    getOrder(orderId: string): Promise<{ order: MailOrder }> {
      return client.get<{ order: MailOrder }>(`/c/mailbox/orders/${encodeURIComponent(orderId)}`);
    },
  };
}

export type MailApi = ReturnType<typeof createMailApi>;
