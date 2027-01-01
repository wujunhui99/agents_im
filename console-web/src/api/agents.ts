import { createApiClient, type ApiClient } from './client';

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

export type MailSummaryResponse = {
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
  getSummary: () => Promise<MailSummaryResponse>;
  listMessages: (
    mailboxId: string,
    params?: ListMailMessagesParams,
  ) => Promise<MailMessagePage>;
  readMessage: (mailboxId: string, messageId: string) => Promise<{ message: MailMessage }>;
};

function mailboxMessagesPath(mailboxId: string) {
  return `/c/mailbox/mailboxes/${encodeURIComponent(mailboxId)}/messages`;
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
    getSummary() {
      return api.get<MailSummaryResponse>('/c/mailbox/summary');
    },
    listMessages(mailboxId, params = {}) {
      return api.get<MailMessagePage>(`${mailboxMessagesPath(mailboxId)}?${messagesQuery(params)}`);
    },
    readMessage(mailboxId, messageId) {
      return api.get<{ message: MailMessage }>(
        `${mailboxMessagesPath(mailboxId)}/${encodeURIComponent(messageId)}`,
      );
    },
  };
}
