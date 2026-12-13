import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { DevicesApi, LoginDevice } from '../api/devices';
import { I18nProvider } from '../i18n';
import { DeviceSessionsItem } from './DeviceSessions';

const now = Date.now();

function device(overrides: Partial<LoginDevice>): LoginDevice {
  return {
    id: 'jti_default',
    device_name: 'macOS · Chrome',
    current: false,
    ip: '203.0.113.9',
    last_seen_at: new Date(now - 2 * 60 * 60 * 1000).toISOString(),
    ...overrides,
  };
}

function makeApi(devices: LoginDevice[]): DevicesApi & {
  list: ReturnType<typeof vi.fn>;
  revoke: ReturnType<typeof vi.fn>;
  logoutAll: ReturnType<typeof vi.fn>;
} {
  return {
    list: vi.fn().mockResolvedValue({ total: devices.length, devices }),
    revoke: vi.fn().mockResolvedValue({ id: 'jti_other', revoked: true }),
    logoutAll: vi.fn().mockResolvedValue({ revoked_count: devices.length, kept_current: false }),
  };
}

function renderItem(api: DevicesApi, onSignedOut?: () => void) {
  return render(
    <I18nProvider>
      <ul>
        <DeviceSessionsItem devicesApi={api} onSignedOut={onSignedOut} />
      </ul>
    </I18nProvider>,
  );
}

describe('DeviceSessionsItem', () => {
  it('shows the session count and opens the list with the current device labelled', async () => {
    const user = userEvent.setup();
    const api = makeApi([
      device({ id: 'jti_current', current: true, device_name: 'macOS · Chrome' }),
      device({ id: 'jti_other', device_name: 'iPhone · Safari' }),
    ]);
    renderItem(api);

    expect(await screen.findByText('2 个活跃会话')).toBeInTheDocument();
    expect(screen.queryByText('iPhone · Safari')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '管理' }));
    const dialog = await screen.findByRole('dialog', { name: '登录设备' });
    expect(within(dialog).getByText('macOS · Chrome')).toBeInTheDocument();
    expect(within(dialog).getByText('iPhone · Safari')).toBeInTheDocument();
    expect(within(dialog).getByText('当前设备')).toBeInTheDocument();
    // The current device has no self-revoke button; only the other device does.
    expect(within(dialog).getAllByRole('button', { name: '退出' })).toHaveLength(1);
  });

  it('revokes another device after an inline confirmation', async () => {
    const user = userEvent.setup();
    const api = makeApi([
      device({ id: 'jti_current', current: true }),
      device({ id: 'jti_other', device_name: 'iPhone · Safari' }),
    ]);
    api.list
      .mockResolvedValueOnce({
        total: 2,
        devices: [device({ id: 'jti_current', current: true }), device({ id: 'jti_other', device_name: 'iPhone · Safari' })],
      })
      .mockResolvedValueOnce({ total: 1, devices: [device({ id: 'jti_current', current: true })] });
    renderItem(api);

    await user.click(await screen.findByRole('button', { name: '管理' }));
    const dialog = await screen.findByRole('dialog', { name: '登录设备' });
    await user.click(within(dialog).getByRole('button', { name: '退出' }));
    await user.click(within(dialog).getByRole('button', { name: '确认退出' }));

    expect(api.revoke).toHaveBeenCalledWith('jti_other');
    expect(await screen.findByText('该设备已退出登录')).toBeInTheDocument();
    expect(api.list).toHaveBeenCalledTimes(2);
  });

  it('signs out everywhere after confirmation and notifies the app', async () => {
    const user = userEvent.setup();
    const onSignedOut = vi.fn();
    const api = makeApi([
      device({ id: 'jti_current', current: true }),
      device({ id: 'jti_other', device_name: 'iPhone · Safari' }),
    ]);
    renderItem(api, onSignedOut);

    await user.click(await screen.findByRole('button', { name: '管理' }));
    const dialog = await screen.findByRole('dialog', { name: '登录设备' });
    await user.click(within(dialog).getByRole('button', { name: '退出所有设备（2 个）' }));
    await user.click(within(dialog).getByRole('button', { name: '确认全部退出（含当前设备）' }));

    expect(api.logoutAll).toHaveBeenCalledWith(false);
    expect(onSignedOut).toHaveBeenCalledTimes(1);
  });

  it('shows the empty state when there is no active session', async () => {
    const user = userEvent.setup();
    renderItem(makeApi([]));

    expect(await screen.findByText('0 个活跃会话')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '管理' }));
    expect(await screen.findByText('暂无活跃会话')).toBeInTheDocument();
  });

  it('surfaces a load error with a retry that recovers', async () => {
    const user = userEvent.setup();
    const api = makeApi([device({ id: 'jti_other' })]);
    api.list.mockRejectedValueOnce(new Error('network down')).mockResolvedValueOnce({
      total: 1,
      devices: [device({ id: 'jti_other' })],
    });
    renderItem(api);

    expect(await screen.findByText('登录设备暂不可用')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '管理' }));
    const dialog = await screen.findByRole('dialog', { name: '登录设备' });
    // The row carries the localized summary; the dialog exposes the detailed
    // error plus a retry instead of logging to the console.
    expect(within(dialog).getByRole('alert')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: '刷新' }));
    expect(await within(dialog).findByText('macOS · Chrome')).toBeInTheDocument();
  });

  it('reports a failed revoke instead of silently dropping it', async () => {
    const user = userEvent.setup();
    const api = makeApi([
      device({ id: 'jti_current', current: true }),
      device({ id: 'jti_other', device_name: 'iPhone · Safari' }),
    ]);
    api.revoke.mockRejectedValueOnce(new Error('server error'));
    renderItem(api);

    await user.click(await screen.findByRole('button', { name: '管理' }));
    const dialog = await screen.findByRole('dialog', { name: '登录设备' });
    await user.click(within(dialog).getByRole('button', { name: '退出' }));
    await user.click(within(dialog).getByRole('button', { name: '确认退出' }));

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('退出失败，请稍后重试');
  });
});
