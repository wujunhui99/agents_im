import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PasskeySettings } from './PasskeySettings';
import { I18nProvider, setLocale } from '../i18n';
import type { PasskeyApi, PasskeyCredential } from '../api/passkey';
import { ApiError } from '../api/client';

const passkeyUtils = vi.hoisted(() => ({
  supported: true,
  runPasskeyRegistration: vi.fn(),
  isPasskeyCancelled: vi.fn(),
}));

vi.mock('../utils/passkey', () => ({
  isPasskeySupported: () => passkeyUtils.supported,
  isPasskeyCancelled: (error: unknown) => passkeyUtils.isPasskeyCancelled(error),
  runPasskeyRegistration: (...args: unknown[]) => passkeyUtils.runPasskeyRegistration(...args),
}));

vi.mock('../utils/deviceName', () => ({
  buildPasskeyName: () => 'macOS · Chrome · 7F3A',
}));

const credential: PasskeyCredential = {
  id: 'pk_1',
  name: 'MacBook',
  created_at: '2026-01-02T03:04:05Z',
  last_used_at: '2026-02-03T04:05:06Z',
  backup_eligible: true,
  backup_state: true,
  transports: ['internal'],
};

function fakeApi(overrides: Partial<PasskeyApi> = {}): PasskeyApi {
  return {
    beginLogin: vi.fn(),
    finishLogin: vi.fn(),
    beginRegistration: vi.fn(),
    finishRegistration: vi.fn(),
    list: vi.fn().mockResolvedValue({ credentials: [], fallback_login_available: true }),
    rename: vi.fn().mockResolvedValue(credential),
    revoke: vi.fn().mockResolvedValue({ revoked: true, remaining_count: 0 }),
    ...overrides,
  };
}

function renderSettings(api: PasskeyApi) {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <PasskeySettings passkeyApi={api} featureEnabled />
    </I18nProvider>,
  );
}

describe('PasskeySettings', () => {
  beforeEach(() => {
    setLocale('zh-CN');
    passkeyUtils.supported = true;
    passkeyUtils.runPasskeyRegistration.mockReset();
    passkeyUtils.isPasskeyCancelled.mockReset().mockReturnValue(false);
  });

  it('shows the unsupported note and no add button when WebAuthn is unavailable', async () => {
    passkeyUtils.supported = false;
    renderSettings(fakeApi());
    expect(await screen.findByText('当前浏览器不支持通行密钥')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '添加通行密钥' })).not.toBeInTheDocument();
  });

  it('renders nothing when the server flag is off', () => {
    const { container } = render(
      <I18nProvider initialLocale="zh-CN">
        <PasskeySettings passkeyApi={fakeApi()} featureEnabled={false} />
      </I18nProvider>,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('lists credentials with created/last-used and backup badges', async () => {
    const api = fakeApi({
      list: vi.fn().mockResolvedValue({ credentials: [credential], fallback_login_available: true }),
    });
    renderSettings(api);
    expect(await screen.findByText('MacBook')).toBeInTheDocument();
    expect(screen.getByText(/创建于/)).toBeInTheDocument();
    expect(screen.getByText(/最后使用/)).toBeInTheDocument();
    expect(screen.getByText('可备份')).toBeInTheDocument();
    expect(screen.getByText('已同步')).toBeInTheDocument();
  });

  it('adds a passkey and reloads the list', async () => {
    const user = userEvent.setup();
    const list = vi
      .fn()
      .mockResolvedValueOnce({ credentials: [], fallback_login_available: true })
      .mockResolvedValueOnce({ credentials: [credential], fallback_login_available: true });
    const api = fakeApi({ list });
    passkeyUtils.runPasskeyRegistration.mockResolvedValue(credential);
    renderSettings(api);

    expect(await screen.findByText('还没有添加通行密钥')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '添加通行密钥' }));

    expect(await screen.findByText('已添加通行密钥')).toBeInTheDocument();
    expect(passkeyUtils.runPasskeyRegistration).toHaveBeenCalledWith(api, 'macOS · Chrome · 7F3A');
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  });

  it('reports a cancelled registration without breaking the page', async () => {
    const user = userEvent.setup();
    const cancelled = new Error('cancelled');
    passkeyUtils.runPasskeyRegistration.mockRejectedValue(cancelled);
    passkeyUtils.isPasskeyCancelled.mockReturnValue(true);
    renderSettings(fakeApi());

    await user.click(await screen.findByRole('button', { name: '添加通行密钥' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('已取消添加通行密钥');
    expect(screen.getByRole('button', { name: '添加通行密钥' })).toBeEnabled();
  });

  it('reports a failed registration and keeps retry available', async () => {
    const user = userEvent.setup();
    passkeyUtils.runPasskeyRegistration.mockRejectedValue(new Error('network down'));
    renderSettings(fakeApi());

    await user.click(await screen.findByRole('button', { name: '添加通行密钥' }));
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '添加通行密钥' })).toBeEnabled();
  });

  it('warns and disables revoke for the last credential without a fallback', async () => {
    const api = fakeApi({
      list: vi.fn().mockResolvedValue({ credentials: [credential], fallback_login_available: false }),
    });
    renderSettings(api);
    expect(await screen.findByText(/这是最后一个通行密钥/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '撤销' })).toBeDisabled();
  });

  it('revokes a passkey after explicit confirmation when a fallback exists', async () => {
    const user = userEvent.setup();
    const list = vi
      .fn()
      .mockResolvedValueOnce({ credentials: [credential], fallback_login_available: true })
      .mockResolvedValueOnce({ credentials: [], fallback_login_available: true });
    const revoke = vi.fn().mockResolvedValue({ revoked: true, remaining_count: 0 });
    const api = fakeApi({ list, revoke });
    renderSettings(api);

    await user.click(await screen.findByRole('button', { name: '撤销' }));
    await user.click(screen.getByRole('button', { name: '确认撤销' }));

    expect(revoke).toHaveBeenCalledWith('pk_1');
    expect(await screen.findByText('已撤销通行密钥')).toBeInTheDocument();
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  });

  it('surfaces the server last-credential rejection', async () => {
    const user = userEvent.setup();
    const revoke = vi
      .fn()
      .mockRejectedValue(new ApiError({ code: 'PASSKEY_LAST_CREDENTIAL', message: 'last', status: 409, data: null }));
    const api = fakeApi({
      list: vi.fn().mockResolvedValue({ credentials: [credential], fallback_login_available: true }),
      revoke,
    });
    renderSettings(api);

    await user.click(await screen.findByRole('button', { name: '撤销' }));
    await user.click(screen.getByRole('button', { name: '确认撤销' }));
    expect(await screen.findByText('这是最后一种登录方式，不能撤销')).toBeInTheDocument();
  });

  it('renames a passkey inline', async () => {
    const user = userEvent.setup();
    const renamed = { ...credential, name: 'Work laptop' };
    const rename = vi.fn().mockResolvedValue(renamed);
    const api = fakeApi({
      list: vi.fn().mockResolvedValue({ credentials: [credential], fallback_login_available: true }),
      rename,
    });
    renderSettings(api);

    await user.click(await screen.findByRole('button', { name: '重命名' }));
    const input = screen.getByLabelText('通行密钥名称');
    await user.clear(input);
    await user.type(input, 'Work laptop');
    await user.click(screen.getByRole('button', { name: '保存名称' }));

    expect(rename).toHaveBeenCalledWith('pk_1', 'Work laptop');
    expect(await screen.findByText('Work laptop')).toBeInTheDocument();
  });
});
