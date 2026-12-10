import { useCallback, useEffect, useMemo, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { createApiClient } from '../api/client';
import { fetchFeatureFlags } from '../api/features';
import { createPasskeyApi, type PasskeyApi } from '../api/passkey';
import { readStoredSession } from '../auth/session';
import { Button } from '../components/ui/Button';
import { Modal } from '../components/ui/Modal';
import { PasskeySettings } from './PasskeySettings';
import { useI18n } from '../i18n';

/**
 * Account-security row for passkeys. It deliberately exposes only the count
 * until the user opens the management dialog; the credential list and actions
 * live in the dialog.
 */
export function PasskeySecurityItem({ passkeyApi }: { passkeyApi?: PasskeyApi }) {
  const { t, translateError } = useI18n();
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [count, setCount] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [open, setOpen] = useState(false);
  const api = useMemo(
    () =>
      passkeyApi ??
      createPasskeyApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [passkeyApi],
  );

  const load = useCallback(async () => {
    if (enabled !== true) {
      return;
    }
    setLoading(true);
    setError('');
    try {
      const data = await api.list();
      setCount(data.credentials.length);
    } catch (caughtError) {
      setError(translateError(caughtError, 'me.passkey.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, enabled, translateError]);

  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => {
        if (!cancelled) {
          setEnabled(flags.passkey_enabled === true);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setEnabled(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const summary =
    enabled === false
      ? t('me.security.passkeyDisabled')
      : loading && count === null
        ? t('me.security.passkeyLoading')
        : error
          ? t('me.security.passkeyCountUnavailable')
          : t('me.security.passkeyCount', { count: count ?? 0 });

  return (
    <li>
      <span className="account-security-row-icon" aria-hidden="true">
        <ShieldCheck size={17} />
      </span>
      <span className="account-security-copy">
        <strong>{t('me.security.passkey')}</strong>
        <span>{summary}</span>
      </span>
      {enabled ? (
        <Button variant="outlined" size="small" onClick={() => setOpen(true)}>
          {t('me.security.manage')}
        </Button>
      ) : null}
      <Modal
        open={open}
        title={t('me.passkey.title')}
        description={t('me.passkey.helper')}
        closeLabel={t('common.action.close')}
        onClose={() => {
          setOpen(false);
          void load();
        }}
      >
        <PasskeySettings passkeyApi={api} featureEnabled={enabled === true} hideHeader />
      </Modal>
    </li>
  );
}
