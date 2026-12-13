import { useCallback, useEffect, useMemo, useState } from 'react';
import { Laptop } from 'lucide-react';
import { createApiClient } from '../api/client';
import { createDevicesApi, type DevicesApi, type LoginDevice } from '../api/devices';
import { readStoredSession } from '../auth/session';
import { Button } from '../components/ui/Button';
import { Modal } from '../components/ui/Modal';
import { useI18n } from '../i18n';
import { formatRelativeTime } from '../utils/time';

type DeviceSessionsItemProps = {
  /** App/test injected API; standalone renders fall back to the stored JWT. */
  devicesApi?: DevicesApi;
  /** Called after "sign out everywhere" revoked the current session as well. */
  onSignedOut?: () => void;
};

type Notice = { kind: 'success' | 'error'; message: string };

/**
 * Account-security row for login devices/active sessions.
 *
 * The row shows only the count until the user opens the dialog; the session
 * list, per-device revoke and "sign out everywhere" live in the dialog. The
 * current device is labelled and never offers a self-revoke button.
 */
export function DeviceSessionsItem({ devicesApi, onSignedOut }: DeviceSessionsItemProps) {
  const { locale, t, formatDate, translateError } = useI18n();
  const [devices, setDevices] = useState<LoginDevice[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [open, setOpen] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [confirmId, setConfirmId] = useState<string | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);

  const fallbackApi = useMemo(
    () => createDevicesApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );
  const api = devicesApi ?? fallbackApi;

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.list();
      setDevices(data.devices ?? []);
    } catch (caughtError) {
      setError(translateError(caughtError, 'me.devices.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, translateError]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleRevoke(device: LoginDevice) {
    if (busyId) {
      return;
    }
    setBusyId(device.id);
    setNotice(null);
    try {
      await api.revoke(device.id);
      setConfirmId(null);
      setNotice({ kind: 'success', message: t('me.devices.revoked') });
      await load();
    } catch {
      // Mutations report a stable localized message; the raw backend text is
      // not user-actionable and would leak English into the zh-CN UI.
      setNotice({ kind: 'error', message: t('me.devices.revokeFailed') });
    } finally {
      setBusyId(null);
    }
  }

  async function handleLogoutAll() {
    if (busyId) {
      return;
    }
    setBusyId('__all__');
    setNotice(null);
    try {
      const result = await api.logoutAll(false);
      setConfirmAll(false);
      setDevices([]);
      setOpen(false);
      setNotice({
        kind: 'success',
        message: t('me.devices.logoutAllDone', { count: result.revoked_count }),
      });
      onSignedOut?.();
    } catch {
      setNotice({ kind: 'error', message: t('me.devices.logoutAllFailed') });
    } finally {
      setBusyId(null);
    }
  }

  const summary = error && devices === null
    ? t('me.security.devicesUnavailable')
    : devices === null
      ? t('me.security.devicesLoading')
      : t('me.security.devicesCount', { count: devices.length });

  const relativeTime = useCallback(
    (value?: string) => {
      if (!value) {
        return '';
      }
      const timestamp = Date.parse(value);
      if (!Number.isFinite(timestamp)) {
        return '';
      }
      return formatRelativeTime(timestamp, { locale, t, formatDate });
    },
    [formatDate, locale, t],
  );

  function metaLine(device: LoginDevice): string {
    const parts: string[] = [];
    if (device.ip) {
      parts.push(device.ip);
    }
    const lastSeen = relativeTime(device.last_seen_at);
    if (lastSeen) {
      parts.push(t('me.devices.lastSeen', { time: lastSeen }));
    } else {
      const createdAt = relativeTime(device.created_at);
      if (createdAt) {
        parts.push(t('me.devices.createdAt', { time: createdAt }));
      }
    }
    return parts.join(' · ');
  }

  return (
    <li>
      <span className="account-security-row-icon" aria-hidden="true">
        <Laptop size={17} />
      </span>
      <span className="account-security-copy">
        <strong>{t('me.security.devices')}</strong>
        <span>{summary}</span>
      </span>
      <Button variant="outlined" size="small" onClick={() => setOpen(true)}>
        {t('me.security.manage')}
      </Button>
      <Modal
        open={open}
        title={t('me.devices.title')}
        description={t('me.devices.helper')}
        closeLabel={t('common.action.close')}
        onClose={() => {
          setOpen(false);
          setConfirmAll(false);
          setConfirmId(null);
        }}
      >
        {loading && devices === null ? (
          <p className="device-empty" role="status">
            {t('me.devices.loading')}
          </p>
        ) : null}

        {error ? (
          <div className="device-error-block">
            <p className="form-error" role="alert">
              {error}
            </p>
            <Button variant="text" size="small" onClick={() => void load()}>
              {t('common.action.refresh')}
            </Button>
          </div>
        ) : null}

        {!loading && !error && devices !== null && devices.length === 0 ? (
          <p className="device-empty" role="status">
            {t('me.devices.empty')}
          </p>
        ) : null}

        {devices !== null && devices.length > 0 ? (
          <ul className="device-list" aria-label={t('me.devices.aria')}>
            {devices.map((device) => {
              const confirming = confirmId === device.id;
              return (
                <li className="device-item" key={device.id}>
                  <div className="device-item-main">
                    <div className="device-item-title">
                      <strong>{device.device_name || t('me.devices.unknown')}</strong>
                      {device.current ? (
                        <span className="device-current-badge">{t('me.devices.current')}</span>
                      ) : null}
                    </div>
                    {metaLine(device) ? <p className="device-meta">{metaLine(device)}</p> : null}
                  </div>
                  <div className="device-item-actions">
                    {device.current ? (
                      <span className="device-current-hint">{t('me.devices.currentHint')}</span>
                    ) : confirming ? (
                      <>
                        <Button
                          variant="tonal"
                          size="small"
                          className="device-revoke-confirm"
                          onClick={() => void handleRevoke(device)}
                          disabled={busyId !== null}
                        >
                          {busyId === device.id ? t('me.devices.revoking') : t('me.devices.revokeConfirm')}
                        </Button>
                        <Button variant="text" size="small" onClick={() => setConfirmId(null)}>
                          {t('common.action.cancel')}
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="text"
                        size="small"
                        className="device-revoke"
                        onClick={() => setConfirmId(device.id)}
                        disabled={busyId !== null}
                      >
                        {t('me.devices.revoke')}
                      </Button>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
        ) : null}

        {devices !== null && devices.length > 0 ? (
          <div className="device-footer">
            {confirmAll ? (
              <>
                <Button
                  variant="tonal"
                  size="small"
                  className="device-logout-all-confirm"
                  onClick={() => void handleLogoutAll()}
                  disabled={busyId !== null}
                  loading={busyId === '__all__'}
                >
                  {t('me.devices.logoutAllConfirm')}
                </Button>
                <Button variant="text" size="small" onClick={() => setConfirmAll(false)} disabled={busyId !== null}>
                  {t('common.action.cancel')}
                </Button>
              </>
            ) : (
              <Button
                variant="text"
                size="small"
                className="device-logout-all"
                onClick={() => setConfirmAll(true)}
                disabled={busyId !== null}
              >
                {t('me.devices.logoutAllWithCount', { count: devices.length })}
              </Button>
            )}
          </div>
        ) : null}

        {notice ? (
          <p
            className={notice.kind === 'error' ? 'device-notice device-notice-error' : 'device-notice'}
            role={notice.kind === 'error' ? 'alert' : 'status'}
          >
            {notice.message}
          </p>
        ) : null}
      </Modal>
    </li>
  );
}
