import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { EMPTY_AGENT_COPY_KEY } from '../components/EmptyAgentState';
import { validatePurchaseQuantity } from '../utils/billing';
import { describeAuthError, describeClaimError, describeGenericError } from '../utils/errors';
import { validateMailboxPrefix } from '../utils/validation';
import {
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  TEST_AGENT,
  agentSummaryKey,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
} from '../test/utils';
import {
  I18nProvider,
  getLocale,
  hasTranslation,
  normalizeLocale,
  resolveInitialLocale,
  setLocale,
  translate,
  useI18n,
} from './index';
import { enUS } from './locales/en-US';
import { zhCN } from './locales/zh-CN';

afterEach(() => {
  vi.unstubAllGlobals();
  setLocale('zh-CN');
  document.documentElement.lang = 'zh-CN';
});

describe('locale resolution', () => {
  it('normalizes zh-* to zh-CN and en-* to en-US', () => {
    expect(normalizeLocale('zh')).toBe('zh-CN');
    expect(normalizeLocale('zh-CN')).toBe('zh-CN');
    expect(normalizeLocale('zh-TW')).toBe('zh-CN');
    expect(normalizeLocale('en')).toBe('en-US');
    expect(normalizeLocale('EN-gb')).toBe('en-US');
    expect(normalizeLocale('fr-FR')).toBeNull();
    expect(normalizeLocale('')).toBeNull();
  });

  it('maps zh to zh-CN, en to en-US, and unsupported languages to en-US', () => {
    expect(resolveInitialLocale({ language: 'zh-CN' })).toBe('zh-CN');
    expect(resolveInitialLocale({ language: 'en-US' })).toBe('en-US');
    expect(resolveInitialLocale({ languages: ['zh-TW'] })).toBe('zh-CN');
    expect(resolveInitialLocale({ languages: ['fr-FR', 'ja-JP'] })).toBe('en-US');
    expect(resolveInitialLocale({ languages: ['fr-FR', 'en-GB'] })).toBe('en-US');
    expect(resolveInitialLocale({ languages: ['fr-FR', 'zh-CN'] })).toBe('zh-CN');
  });

  it('falls back to zh-CN when no browser language is available', () => {
    expect(resolveInitialLocale({ language: '' })).toBe('zh-CN');
    expect(resolveInitialLocale({ language: null })).toBe('zh-CN');
    expect(resolveInitialLocale({ languages: [] })).toBe('zh-CN');
    expect(resolveInitialLocale({ languages: ['  '] })).toBe('zh-CN');
  });

  it('negotiates from navigator.languages, then navigator.language', () => {
    vi.stubGlobal('navigator', { language: 'zh-CN', languages: ['zh-CN', 'en'] });
    expect(resolveInitialLocale()).toBe('zh-CN');

    vi.stubGlobal('navigator', { language: 'en-GB', languages: ['en-GB'] });
    expect(resolveInitialLocale()).toBe('en-US');

    vi.stubGlobal('navigator', { language: 'fr-FR', languages: ['fr-FR'] });
    expect(resolveInitialLocale()).toBe('en-US');

    // navigator.languages empty: fall back to navigator.language
    vi.stubGlobal('navigator', { language: 'zh-TW', languages: [] });
    expect(resolveInitialLocale()).toBe('zh-CN');

    // unsupported entries are skipped while later candidates are still checked
    vi.stubGlobal('navigator', { language: 'zh-CN', languages: ['fr-FR'] });
    expect(resolveInitialLocale()).toBe('zh-CN');

    // no usable browser language at all
    vi.stubGlobal('navigator', {});
    expect(resolveInitialLocale()).toBe('zh-CN');
  });
});

describe('document language', () => {
  it('sets document.documentElement.lang from the negotiated locale', async () => {
    vi.stubGlobal('navigator', { language: 'en-US', languages: ['en-US'] });
    const first = render(
      <I18nProvider>
        <span>probe</span>
      </I18nProvider>,
    );
    await waitFor(() => expect(document.documentElement.lang).toBe('en-US'));
    first.unmount();

    vi.stubGlobal('navigator', { language: 'zh-CN', languages: ['zh-CN'] });
    render(
      <I18nProvider>
        <span>probe</span>
      </I18nProvider>,
    );
    await waitFor(() => expect(document.documentElement.lang).toBe('zh-CN'));
  });
});

describe('English rendering', () => {
  beforeEach(resetTestEnvironment);

  it('renders the auth/landing page in English without Chinese text or a language switcher', async () => {
    renderAppAt('/', { locale: 'en-US' });

    expect(screen.getByRole('heading', { name: 'Welcome back' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Public pricing' })).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { level: 1, name: 'Every agent gets a real inbox.' }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText('Email address')).toBeInTheDocument();
    expect(screen.getByLabelText('Email verification code')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Continue with Google' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Pricing' })).toHaveAttribute('href', '/pricing.html');
    expect(screen.getByRole('link', { name: 'Privacy Policy' })).toHaveAttribute(
      'href',
      '/privacy.html',
    );
    expect(screen.getByRole('link', { name: 'Terms of Service' })).toHaveAttribute(
      'href',
      '/terms.html',
    );
    expect(screen.queryByRole('button', { name: 'English' })).not.toBeInTheDocument();
    expect(screen.queryByText('Language')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/[\u4e00-\u9fff]/);
    await waitFor(() => expect(document.documentElement.lang).toBe('en-US'));
    expect(document.title).toBe('Agent Mail — Inbound Email Inboxes for AI Agents (MCP & REST)');
  });

  it('renders the overview UI in English without Chinese text', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
      }),
    );
    renderAppAt('/', { locale: 'en-US' });

    expect(await screen.findByText('research@agtim.io')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Overview' })).toBeInTheDocument();
    expect(screen.getByText('Primary')).toBeInTheDocument();
    expect(screen.getByRole('progressbar', { name: 'Mailbox quota usage' })).toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: /Claim mailbox/ }).length).toBeGreaterThan(0);
    expect(screen.getByRole('complementary', { name: 'Main navigation' })).toBeInTheDocument();
    expect(screen.getByRole('navigation', { name: 'Workspace' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Billing' })).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/[\u4e00-\u9fff]/);
    await waitFor(() => expect(document.documentElement.lang).toBe('en-US'));
  });
});

describe('translation catalogs', () => {
  it('keeps zh-CN and en-US keys in parity with no Chinese in en-US', () => {
    const zhKeys = Object.keys(zhCN).sort();
    const enKeys = Object.keys(enUS).sort();
    expect(enKeys).toEqual(zhKeys);
    for (const key of zhKeys) {
      expect(zhCN[key as keyof typeof zhCN]).not.toBe('');
      expect(enUS[key as keyof typeof enUS]).not.toBe('');
    }
    expect(Object.values(enUS).join('\n')).not.toMatch(/[\u4e00-\u9fff]/);
  });

  it('interpolates named variables and reports missing keys', () => {
    expect(
      translate('zh-CN', 'auth.code.sent', { email: 'a@b.test', minutes: 10 }),
    ).toBe('验证码已发送至 a@b.test，10 分钟内有效。请查收邮箱（包括垃圾邮件箱）。');
    expect(translate('en-US', 'auth.code.sent', { email: 'a@b.test', minutes: 10 })).toBe(
      'A verification code was sent to a@b.test and is valid for 10 minutes. Check your inbox (including spam).',
    );
    expect(translate('en-US', 'emptyAgent.copy')).toContain('Agents IM MCP');
    expect(hasTranslation(EMPTY_AGENT_COPY_KEY)).toBe(true);
    expect(hasTranslation('missing.key')).toBe(false);
  });

  it('localizes validation and error mapping for an explicit locale', () => {
    expect(validateMailboxPrefix('', 'en-US')).toBe('Enter a mailbox prefix.');
    expect(validateMailboxPrefix('ab', 'zh-CN')).toBe('邮箱前缀长度需为 3–32 个字符。');
    expect(validatePurchaseQuantity('', 20, 'en-US')).toEqual({
      ok: false,
      message: 'Enter a quantity.',
    });
    expect(validatePurchaseQuantity('19', 20, 'en-US')).toEqual({
      ok: false,
      message: 'Minimum purchase is 20.',
    });
    const network = new ApiError({ code: 'NETWORK_ERROR', message: 'offline', status: 0 });
    expect(describeAuthError(network, 'code', 'en-US')).toBe(
      'Network connection failed. Check your connection and try again.',
    );
    expect(describeClaimError(network, 'en-US')).toBe(
      'Network connection failed. Check your connection and try again.',
    );
    expect(describeGenericError(network, undefined, 'en-US')).toBe(
      'Network connection failed. Check your connection and try again.',
    );
    expect(describeClaimError(new ApiError({ code: 'QUOTA_EXCEEDED', message: 'x', status: 409 }), 'en-US')).toContain(
      'Mailbox quota is insufficient',
    );
  });

  it('exposes the locale through the provider and module fallback', () => {
    function Probe() {
      const { locale, t } = useI18n();
      return <span>{locale}|{t('common.retry')}</span>;
    }
    render(
      <I18nProvider initialLocale="en-US">
        <Probe />
      </I18nProvider>,
    );
    expect(screen.getByText('en-US|Retry')).toBeInTheDocument();
    setLocale('zh-CN');
    expect(getLocale()).toBe('zh-CN');
  });
});
