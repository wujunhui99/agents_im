import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../i18n';
import { PasskeySecurityItem } from './PasskeySecurityItem';

const api = vi.hoisted(() => ({
  list: vi.fn().mockResolvedValue({
    credentials: [
      { id: 'pk_1', name: 'MacBook', created_at: '2026-01-02T03:04:05Z', transports: [] },
      { id: 'pk_2', name: 'iPhone', created_at: '2026-02-03T04:05:06Z', transports: [] },
    ],
    fallback_login_available: true,
  }),
}));

vi.mock('../api/features', () => ({
  fetchFeatureFlags: vi.fn().mockResolvedValue({ passkey_enabled: true }),
}));
vi.mock('../api/passkey', () => ({
  createPasskeyApi: () => ({ ...api, beginLogin: vi.fn(), finishLogin: vi.fn(), beginRegistration: vi.fn(), finishRegistration: vi.fn(), rename: vi.fn(), revoke: vi.fn() }),
}));

describe('PasskeySecurityItem', () => {
  it('shows only the passkey count until management is opened', async () => {
    const user = userEvent.setup();
    render(
      <I18nProvider>
        <ul>
          <PasskeySecurityItem />
        </ul>
      </I18nProvider>,
    );

    expect(await screen.findByText('已添加 2 个通行密钥')).toBeInTheDocument();
    expect(screen.queryByText('MacBook')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '管理' }));
    expect(await screen.findByRole('dialog', { name: '通行密钥' })).toBeInTheDocument();
  });
});
