import { useCallback, useEffect, useMemo, useState } from 'react';
import { ShieldCheck, Trash2 } from 'lucide-react';
import { ApiError, createApiClient } from '../api/client';
import { fetchFeatureFlags } from '../api/features';
import { createPasskeyApi, type PasskeyApi, type PasskeyCredential } from '../api/passkey';
import { readStoredSession } from '../auth/session';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { TextField } from '../components/ui/TextField';
import { useI18n } from '../i18n';
import { isPasskeyCancelled, isPasskeySupported, runPasskeyRegistration } from '../utils/passkey';
import { detectPasskeyDeviceName } from '../utils/deviceName';

type PasskeySettingsProps = {
  /** App 注入带 JWT 的 client；独立渲染（测试）时回退到本地 session。 */
  passkeyApi?: PasskeyApi;
  /** 测试注入 feature flag；未传时读取 /features。 */
  featureEnabled?: boolean;
  /** Hide the duplicate title/description when rendered inside a Modal. */
  hideHeader?: boolean;
};

type Notice = { kind: 'success' | 'error'; message: string };

/**
 * 「我的 → 通行密钥」管理卡片：添加、列表、重命名、撤销。
 * 最后一个凭证保护由服务端兜底，前端在无其它登录方式时提前禁用撤销。
 */
export function PasskeySettings({ passkeyApi, featureEnabled, hideHeader = false }: PasskeySettingsProps) {
  const { t, formatDate, translateError } = useI18n();
  const [supported] = useState(() => isPasskeySupported());
  const [enabled, setEnabled] = useState<boolean | null>(featureEnabled ?? null);
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState<'add' | string | null>(null);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState<Notice | null>(null);
  const [credentials, setCredentials] = useState<PasskeyCredential[]>([]);
  const [fallbackAvailable, setFallbackAvailable] = useState(false);
  const [confirmRevokeId, setConfirmRevokeId] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState('');

  const fallbackApi = useMemo(
    () => createPasskeyApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );
  const api = passkeyApi ?? fallbackApi;

  useEffect(() => {
    if (featureEnabled !== undefined) {
      return;
    }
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
  }, [featureEnabled]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.list();
      setCredentials(data.credentials);
      setFallbackAvailable(data.fallback_login_available);
    } catch (caughtError) {
      setError(translateError(caughtError, 'me.passkey.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, translateError]);

  useEffect(() => {
    if (!enabled || !supported) {
      return;
    }
    void load();
  }, [enabled, load, supported]);

  async function handleAdd() {
    if (busyAction) {
      return;
    }
    setBusyAction('add');
    setError('');
    setNotice(null);
    try {
      await runPasskeyRegistration(api, detectPasskeyDeviceName());
      setNotice({ kind: 'success', message: t('me.passkey.added') });
      await load();
    } catch (caughtError) {
      if (isPasskeyCancelled(caughtError)) {
        setNotice({ kind: 'error', message: t('me.passkey.cancelled') });
      } else {
        setNotice({ kind: 'error', message: t('me.passkey.addFailed') });
      }
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRevoke(credential: PasskeyCredential) {
    if (busyAction) {
      return;
    }
    setBusyAction(credential.id);
    setError('');
    setNotice(null);
    try {
      await api.revoke(credential.id);
      setConfirmRevokeId(null);
      setNotice({ kind: 'success', message: t('me.passkey.revoked') });
      await load();
    } catch (caughtError) {
      if (caughtError instanceof ApiError && caughtError.code === 'PASSKEY_LAST_CREDENTIAL') {
        setNotice({ kind: 'error', message: t('me.passkey.lastCredentialBlocked') });
      } else {
        setNotice({ kind: 'error', message: t('me.passkey.revokeFailed') });
      }
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRename(credential: PasskeyCredential) {
    const name = renameDraft.trim();
    if (!name || busyAction) {
      return;
    }
    setBusyAction(credential.id);
    setError('');
    setNotice(null);
    try {
      const updated = await api.rename(credential.id, name);
      setCredentials((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      setRenamingId(null);
      setRenameDraft('');
    } catch {
      setNotice({ kind: 'error', message: t('me.passkey.renameFailed') });
    } finally {
      setBusyAction(null);
    }
  }

  // feature flag 未确定或关闭时不渲染，避免在未启用环境暴露入口。
  if (enabled !== true) {
    return null;
  }

  const onlyCredentialWithoutFallback = credentials.length === 1 && !fallbackAvailable;

  return (
    <Card className={hideHeader ? 'passkey-card passkey-card-embedded' : 'passkey-card'} variant="elevated">
      {hideHeader ? (
        supported ? (
          <div className="passkey-modal-toolbar">
            <Button
              variant="outlined"
              size="small"
              className="passkey-add"
              onClick={handleAdd}
              disabled={loading || busyAction !== null}
            >
              {busyAction === 'add' ? t('me.passkey.adding') : t('me.passkey.add')}
            </Button>
          </div>
        ) : null
      ) : (
        <header className="passkey-header">
          <div className="passkey-heading">
            <div>
              <h2>{t('me.passkey.title')}</h2>
              <p>{t('me.passkey.helper')}</p>
            </div>
          </div>
          {supported ? (
            <Button
              variant="outlined"
              size="small"
              className="passkey-add"
              onClick={handleAdd}
              disabled={loading || busyAction !== null}
            >
              {busyAction === 'add' ? t('me.passkey.adding') : t('me.passkey.add')}
            </Button>
          ) : null}
        </header>
      )}

      {!supported ? (
        <p className="passkey-empty" role="status">
          {t('me.passkey.unsupported')}
        </p>
      ) : null}

      {supported && loading ? (
        <p className="passkey-empty" role="status">
          {t('me.passkey.loading')}
        </p>
      ) : null}

      {supported && !loading && error ? (
        <div className="passkey-error-block">
          <p className="form-error" role="alert">
            {error}
          </p>
          <Button variant="text" size="small" onClick={() => void load()}>
            {t('common.action.refresh')}
          </Button>
        </div>
      ) : null}

      {supported && !loading && !error && credentials.length === 0 ? (
        <p className="passkey-empty" role="status">
          {t('me.passkey.empty')}
        </p>
      ) : null}

      {supported && !loading && credentials.length > 0 ? (
        <ul className="passkey-list" aria-label={t('me.passkey.aria')}>
          {credentials.map((credential) => {
            const isRenaming = renamingId === credential.id;
            const isRevoking = confirmRevokeId === credential.id;
            const revokeBlocked = onlyCredentialWithoutFallback;
            return (
              <li className="passkey-item" key={credential.id}>
                <div className="passkey-item-main">
                  {isRenaming ? (
                    <div className="passkey-rename">
                      <TextField
                        label={t('me.passkey.nameLabel')}
                        value={renameDraft}
                        maxLength={120}
                        onChange={(event) => setRenameDraft(event.target.value)}
                        fieldClassName="passkey-rename-field"
                      />
                      <div className="passkey-item-actions">
                        <Button
                          size="small"
                          onClick={() => void handleRename(credential)}
                          disabled={busyAction !== null || !renameDraft.trim()}
                        >
                          {t('me.passkey.renameSave')}
                        </Button>
                        <Button
                          variant="text"
                          size="small"
                          onClick={() => {
                            setRenamingId(null);
                            setRenameDraft('');
                          }}
                        >
                          {t('common.action.cancel')}
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <strong>{credential.name || t('me.passkey.defaultName')}</strong>
                      <p className="passkey-meta">
                        {t('me.passkey.created', { date: safeFormatDate(formatDate, credential.created_at) })}
                        {' · '}
                        {credential.last_used_at
                          ? t('me.passkey.lastUsed', { date: safeFormatDate(formatDate, credential.last_used_at) })
                          : t('me.passkey.neverUsed')}
                      </p>
                      {credential.backup_eligible || credential.backup_state ? (
                        <p className="passkey-badges">
                          <span>{t('me.passkey.backupEligible')}</span>
                          {credential.backup_state ? <span>{t('me.passkey.backupState')}</span> : null}
                        </p>
                      ) : null}
                    </>
                  )}
                </div>

                {!isRenaming ? (
                  <div className="passkey-item-actions">
                    <Button
                      variant="text"
                      size="small"
                      onClick={() => {
                        setRenamingId(credential.id);
                        setRenameDraft(credential.name || t('me.passkey.defaultName'));
                        setConfirmRevokeId(null);
                      }}
                      disabled={busyAction !== null}
                    >
                      {t('me.passkey.rename')}
                    </Button>
                    {isRevoking ? (
                      <>
                        <Button
                          variant="tonal"
                          size="small"
                          className="passkey-revoke-confirm"
                          onClick={() => void handleRevoke(credential)}
                          disabled={busyAction !== null}
                        >
                          {busyAction === credential.id ? t('me.passkey.revoking') : t('me.passkey.revokeConfirm')}
                        </Button>
                        <Button variant="text" size="small" onClick={() => setConfirmRevokeId(null)}>
                          {t('common.action.cancel')}
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="text"
                        size="small"
                        className="passkey-revoke"
                        onClick={() => setConfirmRevokeId(credential.id)}
                        disabled={busyAction !== null || revokeBlocked}
                        title={revokeBlocked ? t('me.passkey.lastCredentialWarning') : undefined}
                      >
                        <Trash2 size={15} aria-hidden="true" />
                        {t('me.passkey.revoke')}
                      </Button>
                    )}
                  </div>
                ) : null}
              </li>
            );
          })}
        </ul>
      ) : null}

      {supported && onlyCredentialWithoutFallback ? (
        <p className="passkey-warning" role="status">
          <ShieldCheck size={15} aria-hidden="true" />
          {t('me.passkey.lastCredentialWarning')}
        </p>
      ) : null}

      {notice ? (
        <p
          className={notice.kind === 'error' ? 'passkey-notice passkey-notice-error' : 'passkey-notice'}
          role={notice.kind === 'error' ? 'alert' : 'status'}
        >
          {notice.message}
        </p>
      ) : null}
    </Card>
  );
}

/** 后端返回 RFC3339；坏值不能让整张卡片崩掉。 */
function safeFormatDate(format: (value: string, options?: Intl.DateTimeFormatOptions) => string, value: string): string {
  try {
    return format(value, { dateStyle: 'medium' });
  } catch {
    return value;
  }
}
