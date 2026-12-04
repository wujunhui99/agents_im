import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { MePage } from '../pages/MePage';
import {
  I18nProvider,
  LOCALE_STORAGE_KEY,
  hasTranslation,
  localizeError,
  resolveInitialLocale,
  setLocale,
  translate,
  useI18n,
} from './index';

const profile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice Chen',
  name: 'Alice Chen',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
  account_type: 'user' as const,
};

function renderMePage(storage: Storage = window.localStorage) {
  return render(
    <I18nProvider storage={storage}>
      <MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />
    </I18nProvider>,
  );
}

afterEach(() => {
  setLocale('zh-CN');
  localStorage.clear();
});

describe('locale negotiation', () => {
  it('uses a stored choice before the browser language', () => {
    expect(resolveInitialLocale({ stored: 'en-US', language: 'zh-CN' })).toBe('en-US');
    expect(resolveInitialLocale({ stored: 'zh-CN', language: 'en-US' })).toBe('zh-CN');
  });

  it('detects Chinese browsers as zh-CN and other languages as en-US', () => {
    expect(resolveInitialLocale({ stored: null, language: 'zh-CN' })).toBe('zh-CN');
    expect(resolveInitialLocale({ stored: null, language: 'zh-TW' })).toBe('zh-CN');
    expect(resolveInitialLocale({ stored: null, language: 'en-GB' })).toBe('en-US');
    expect(resolveInitialLocale({ stored: null, language: 'fr-FR' })).toBe('en-US');
  });

  it('falls back to the product default when no language is available', () => {
    expect(resolveInitialLocale({ stored: null, language: '' })).toBe('zh-CN');
    expect(resolveInitialLocale({ stored: 'unsupported', language: '' })).toBe('zh-CN');
  });
});

describe('language switching', () => {
  it('changes the UI, persists the choice, and updates document.lang', async () => {
    const user = userEvent.setup();
    const storage = window.localStorage;
    renderMePage(storage);

    expect(screen.getByText('服务')).toBeInTheDocument();
    expect(screen.getByText('邮箱：alice@example.test')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'English' })).toHaveAttribute('aria-pressed', 'false');

    await user.click(screen.getByRole('button', { name: 'English' }));

    expect(screen.getByText('Services')).toBeInTheDocument();
    expect(screen.getByText('Email: alice@example.test')).toBeInTheDocument();
    expect(screen.getByText('Language')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'English' })).toHaveAttribute('aria-pressed', 'true');
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBe('en-US');
    expect(document.documentElement.lang).toBe('en-US');

    await user.click(screen.getByRole('button', { name: '中文' }));

    expect(screen.getByText('服务')).toBeInTheDocument();
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBe('zh-CN');
    expect(document.documentElement.lang).toBe('zh-CN');
  });

  it('restores a persisted choice on the next visit', async () => {
    window.localStorage.setItem(LOCALE_STORAGE_KEY, 'en-US');
    renderMePage();

    await waitFor(() => expect(screen.getByText('Services')).toBeInTheDocument());
    expect(screen.getByText('Choose the interface language')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'English' })).toHaveAttribute('aria-pressed', 'true');
  });
});

describe('translation helpers', () => {
  it('localizes profile gender and country/region copy', () => {
    expect(translate('zh-CN', 'me.gender.male')).toBe('男');
    expect(translate('zh-CN', 'me.gender.female')).toBe('女');
    expect(translate('zh-CN', 'me.gender.unknown')).toBe('保密');
    expect(translate('en-US', 'me.gender.male')).toBe('Male');
    expect(translate('en-US', 'me.gender.female')).toBe('Female');
    expect(translate('en-US', 'me.gender.unknown')).toBe('Prefer not to say');
    expect(translate('zh-CN', 'me.field.region')).toBe('国家或地区');
    expect(translate('en-US', 'me.field.region')).toBe('Country or region');
    expect(translate('zh-CN', 'me.region.noResults')).toBe('没有匹配的国家或地区');
    expect(translate('en-US', 'me.region.noResults')).toBe('No matching country or region');
    expect(translate('zh-CN', 'me.birthDate.future')).toBe('生日不能晚于今天');
    expect(translate('en-US', 'me.birthDate.future')).toBe('Birth date cannot be in the future');
  });

  it('interpolates named variables', () => {
    expect(translate('zh-CN', 'auth.code.sent', { email: 'a@b.test', minutes: 10 })).toBe(
      '验证码已发送至 a@b.test，10 分钟内有效',
    );
    expect(translate('en-US', 'auth.code.sent', { email: 'a@b.test', minutes: 10 })).toBe(
      'A code was sent to a@b.test and is valid for 10 minutes',
    );
  });

  it('returns the key when a translation is missing', () => {
    expect(translate('en-US', 'missing.key')).toBe('missing.key');
    expect(hasTranslation('missing.key')).toBe(false);
  });

  it('formats numbers and dates with Intl for the active locale', () => {
    function Probe() {
      const { formatDate, formatNumber } = useI18n();
      return (
        <span>
          {formatNumber(12345)}|{formatDate(Date.UTC(2026, 0, 15), { year: 'numeric' })}
        </span>
      );
    }

    render(
      <I18nProvider initialLocale="en-US" storage={null}>
        <Probe />
      </I18nProvider>,
    );

    expect(screen.getByText('12,345|2026')).toBeInTheDocument();
  });
});

describe('backend error code mapping', () => {
  const enT = (key: string, vars?: Record<string, string | number>) => translate('en-US', key, vars);
  const zhT = (key: string, vars?: Record<string, string | number>) => translate('zh-CN', key, vars);

  function apiError(code: string, message: string, status = 400) {
    return new ApiError({ code, message, status, data: null });
  }

  it('maps a known error code to a localized message instead of the backend text', () => {
    expect(localizeError(apiError('RATE_LIMITED', 'too many requests', 429), enT, hasTranslation)).toBe(
      'Too many requests. Please wait a moment and try again.',
    );
    expect(localizeError(apiError('RATE_LIMITED', 'too many requests', 429), zhT, hasTranslation)).toBe(
      '操作过于频繁，请稍后再试',
    );
    expect(localizeError(apiError('INTERNAL', 'database exploded', 500), zhT, hasTranslation)).toBe(
      '服务器开小差了，请稍后重试',
    );
  });

  it('uses auth-context wording for ambiguous codes', () => {
    const error = apiError('UNAUTHENTICATED', 'invalid email or password', 401);
    expect(localizeError(error, enT, hasTranslation, 'error.generic', 'auth')).toBe('Incorrect email or password');
    // 非认证上下文下同一 code 表达“会话失效”。
    expect(localizeError(error, zhT, hasTranslation)).toBe('登录状态已失效，请重新登录');
  });

  it('falls back to the backend message when the code is not mapped', () => {
    expect(localizeError(apiError('SOME_NEW_CODE', 'backend detail'), enT, hasTranslation)).toBe('backend detail');
  });

  it('maps network failures to a localized message', () => {
    expect(localizeError(new TypeError('Failed to fetch'), enT, hasTranslation)).toBe(
      'Network connection failed. Check your connection and try again.',
    );
  });

  it('uses the caller fallback for unknown, message-less errors', () => {
    expect(localizeError(null, enT, hasTranslation, 'error.generic')).toBe('The request failed. Please try again.');
  });
});
