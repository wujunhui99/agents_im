import { render, type RenderResult } from '@testing-library/react';
import { vi } from 'vitest';
import App from '../App';
import type {
  MailAgent,
  MailMessage,
  MailMessageSummary,
  MailOrder,
  MailPlans,
  Mailbox,
  MailQuota,
} from '../api/mail';
import { MAIL_AUTH_STORAGE_KEY, type MailSession } from '../auth/session';
import { I18nProvider, setLocale, type Locale } from '../i18n';

export type MockResult = {
  status?: number;
  body: unknown;
};

export const ok = (data: unknown, status = 200): MockResult => ({
  status,
  body: { code: 'OK', message: 'ok', data },
});

export const fail = (status: number, code: string, message = code): MockResult => ({
  status,
  body: { code, message },
});

export type FetchHandler = (
  method: string,
  url: string,
  init?: RequestInit,
) => MockResult | Promise<MockResult> | undefined;

export type RouteEntry = MockResult | ((init?: RequestInit) => MockResult | Promise<MockResult>);

/** Exact-match route table: keys are `"METHOD /api/..."` including query strings. */
export function routes(table: Record<string, RouteEntry>): FetchHandler {
  return (method, url, init) => {
    const entry = table[`${method} ${url}`];
    if (!entry) {
      return undefined;
    }
    return typeof entry === 'function' ? entry(init) : entry;
  };
}

export function createFetchMock(handler: FetchHandler) {
  return vi.fn(async (input: string | URL | Request, init?: RequestInit): Promise<Response> => {
    const url =
      typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const method = (init?.method ?? 'GET').toUpperCase();
    const result = await handler(method, url, init);
    if (!result) {
      return new Response(
        JSON.stringify({ code: 'UNMOCKED', message: `unmocked ${method} ${url}` }),
        { status: 404, headers: { 'Content-Type': 'application/json' } },
      );
    }
    return new Response(JSON.stringify(result.body), {
      status: result.status ?? 200,
      headers: { 'Content-Type': 'application/json' },
    });
  });
}

export function installFetch(handler: FetchHandler) {
  const mock = createFetchMock(handler);
  vi.stubGlobal('fetch', mock);
  return mock;
}

export const TEST_AGENT: MailAgent = {
  agent_id: 'agt_01TESTAGENTID123456',
  email: 'research@agtim.io',
  display_name: 'Research Agent',
};

export const SECOND_AGENT: MailAgent = {
  agent_id: 'agt_02SECONDAGENTID0000',
  email: 'ops@agtim.io',
  display_name: 'Ops Agent',
};

export const QUOTA_FREE: MailQuota = {
  base_quantity: 3,
  purchased_quantity: 0,
  used_quantity: 1,
  available_quantity: 2,
  claim_capacity: 3,
  service_capacity: 3,
  over_quota: false,
};

export const QUOTA_EXTENDED: MailQuota = {
  base_quantity: 3,
  purchased_quantity: 3,
  used_quantity: 3,
  available_quantity: 3,
  claim_capacity: 6,
  service_capacity: 6,
  over_quota: false,
};

export const PRIMARY_MAILBOX: Mailbox = {
  id: 'mbx_1',
  address: 'research@agtim.io',
  prefix: 'research',
  domain: 'agtim.io',
  is_primary: true,
  status: 'active',
  created_at: '2026-12-01T08:00:00Z',
};

export const READONLY_MAILBOX: Mailbox = {
  id: 'mbx_2',
  address: 'ops@agtim.io',
  prefix: 'ops',
  domain: 'agtim.io',
  is_primary: false,
  status: 'read_only',
  created_at: '2026-12-02T08:00:00Z',
};

export const PLANS: MailPlans = {
  unit_price_usd: '0.20',
  min_quantity: 20,
  term_months: 12,
  currency: 'USD',
  providers: [
    { id: 'waffo', label: 'Waffo', available: true },
    { id: 'creem', label: 'Creem', available: false },
  ],
  default_provider: 'waffo',
};

export const ORDER_PENDING: MailOrder = {
  id: 'ord_123',
  agent_id: TEST_AGENT.agent_id,
  quantity: 20,
  unit_price_usd: '0.20',
  amount_usd: '4.00',
  currency: 'USD',
  provider: 'waffo',
  status: 'pending',
  created_at: '2026-12-29T10:00:00Z',
};

export const MESSAGE_UNREAD: MailMessageSummary = {
  id: 'msg_1',
  from: 'digest@example.com',
  from_name: 'Research Digest',
  to: ['research@agtim.io'],
  subject: 'Quarterly research digest',
  snippet: 'Three papers worth your attention this week.',
  received_at: '2026-12-29T09:30:00Z',
  is_read: false,
  has_attachments: true,
};

export const MESSAGE_READ: MailMessageSummary = {
  id: 'msg_2',
  from: 'ops@example.com',
  to: ['research@agtim.io'],
  subject: 'Deployment finished',
  snippet: 'The staging rollout completed without warnings.',
  received_at: '2026-12-28T18:10:00Z',
  is_read: true,
  has_attachments: false,
};

export const MESSAGE_THIRD: MailMessageSummary = {
  id: 'msg_3',
  from: 'alerts@example.com',
  to: ['research@agtim.io'],
  subject: 'Second page of alerts',
  snippet: 'Older alerts loaded from the next cursor.',
  received_at: '2026-12-27T12:00:00Z',
  is_read: true,
  has_attachments: false,
};

export const FULL_MESSAGE: MailMessage = {
  id: 'msg_1',
  from: 'digest@example.com',
  from_name: 'Research Digest',
  to: ['research@agtim.io'],
  cc: ['ops@example.com'],
  subject: 'Quarterly research digest',
  text_body:
    'Hello team,\n\nRead the full issue at https://example.com/digest for details.',
  html_body: '<p>HTML version should not be used when text exists.</p>',
  received_at: '2026-12-29T09:30:00Z',
  is_read: false,
  attachments: [{ filename: 'digest.pdf', content_type: 'application/pdf', size: 12288 }],
};

export const TEST_SESSION: MailSession = {
  token: 'human-test-token',
  expiresAt: '2099-01-01T00:00:00Z',
  user: {
    userId: 'usr_1',
    email: 'owner@example.com',
    displayName: 'Junhui',
  },
};

export function seedSession(session: MailSession = TEST_SESSION): void {
  window.localStorage.setItem(MAIL_AUTH_STORAGE_KEY, JSON.stringify(session));
}

export function resetTestEnvironment(): void {
  setLocale('zh-CN');
  window.localStorage.clear();
  document.cookie = 'agents_im_sso=; Max-Age=0; path=/';
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
  document.body.style.overflow = '';
}

export function renderAppAt(path: string, options: { locale?: Locale } = {}): RenderResult {
  window.history.replaceState(null, '', path);
  return render(
    <I18nProvider initialLocale={options.locale ?? 'zh-CN'}>
      <App />
    </I18nProvider>,
  );
}

export const agentSummaryKey = `GET /c/mailbox/agents/${TEST_AGENT.agent_id}/summary`;
export const agentMailboxesKey = `POST /c/mailbox/agents/${TEST_AGENT.agent_id}/mailboxes`;
export const agentDomainsKey = `GET /c/mailbox/agents/${TEST_AGENT.agent_id}/domains`;
export const agentOrdersKey = `POST /c/mailbox/agents/${TEST_AGENT.agent_id}/orders`;
export const agentMessagesKey = `GET /c/mailbox/agents/${TEST_AGENT.agent_id}/mailboxes/${PRIMARY_MAILBOX.id}/messages?limit=20`;

export const TEST_DOMAINS = {
  domains: ['agtim.io', 'agenticim.xyz', 'agtrsi.xyz', 'agtsi.xyz'],
  default_domain: 'agtim.io',
};
