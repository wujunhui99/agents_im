import { useCallback, useEffect, useMemo, useState } from 'react';
import { KeyRound, LockKeyhole, ScanFace, ShieldCheck } from 'lucide-react';
import { createApiClient } from '../api/client';
import { fetchFeatureFlags } from '../api/features';
import { createPasskeyApi } from '../api/passkey';
import { readStoredSession } from '../auth/session';
import { Button } from '../components/ui/Button';
import { useI18n } from '../i18n';
import { isPasskeyCancelled, isPasskeySupported, runPasskeyRegistration } from '../utils/passkey';

const DISMISS_KEY_PREFIX = 'agents-im.passkey.prompt.dismissed.v1:';
const PENDING_KEY = 'agents-im.passkey.prompt.pending.v1';

function dismissKey(accountId: string): string {
  return `${DISMISS_KEY_PREFIX}${accountId}`;
}

/**
 * One-time, post-login prompt offering a passkey. It never calls WebAuthn on
 * its own: the browser prompt only opens after the user presses the button.
 * It is hidden for users who already have a credential, who opted out, or
 * whose browser doesn't support WebAuthn.
 */
export function PasskeyLoginPrompt() {
  const { t, translateError } = useI18n();
  const session = readStoredSession();
  const accountId = session?.user.userId ?? '';
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dontAsk, setDontAsk] = useState(false);
  const [error, setError] = useState('');
  const api = useMemo(
    () => createPasskeyApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );

  useEffect(() => {
    // Consume the one-shot marker written by persistSession. This is what makes
    // the prompt "after login" rather than "on every reload with a session".
    const pending = sessionStorage.getItem(PENDING_KEY) === '1';
    sessionStorage.removeItem(PENDING_KEY);
    if (!pending || !accountId || !isPasskeySupported()) {
      return;
    }
    if (localStorage.getItem(dismissKey(accountId)) === '1') {
      return;
    }
    let cancelled = false;
    fetchFeatureFlags()
      .then(async (flags) => {
        if (cancelled || flags.passkey_enabled !== true) {
          return;
        }
        try {
          const data = await api.list();
          if (!cancelled && data.credentials.length === 0) {
            setVisible(true);
          }
        } catch {
          // Login must never be blocked by a prompt failure.
        }
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [accountId, api]);

  const finish = useCallback(() => {
    if (dontAsk && accountId) {
      localStorage.setItem(dismissKey(accountId), '1');
    }
    setVisible(false);
  }, [accountId, dontAsk]);

  const skip = useCallback(() => {
    // Like Clink, Skip is only for this appearance; the next real login may
    // offer it again unless "don't ask again" was checked.
    setVisible(false);
  }, []);

  const create = useCallback(async () => {
    if (busy) {
      return;
    }
    setBusy(true);
    setError('');
    try {
      await runPasskeyRegistration(api);
      if (accountId) {
        localStorage.setItem(dismissKey(accountId), '1');
      }
      setVisible(false);
    } catch (caughtError) {
      if (isPasskeyCancelled(caughtError)) {
        setError(t('auth.passkey.prompt.cancelled'));
      } else {
        setError(translateError(caughtError, 'auth.passkey.prompt.failed'));
      }
    } finally {
      setBusy(false);
    }
  }, [accountId, api, busy, t, translateError]);

  if (!visible) {
    return null;
  }

  return (
    <div className="passkey-prompt-overlay" role="presentation">
      <section
        className="passkey-prompt-card"
        role="dialog"
        aria-modal="true"
        aria-labelledby="passkey-prompt-title"
        aria-describedby="passkey-prompt-body"
      >
        <div className="passkey-prompt-illustration" aria-hidden="true">
          <span className="passkey-prompt-icon"><KeyRound size={22} /></span>
          <span className="passkey-prompt-icon"><LockKeyhole size={22} /></span>
          <span className="passkey-prompt-icon"><ScanFace size={22} /></span>
          <span className="passkey-prompt-shield"><ShieldCheck size={28} /></span>
        </div>
        <h2 id="passkey-prompt-title">{t('auth.passkey.prompt.title')}</h2>
        <p id="passkey-prompt-body">{t('auth.passkey.prompt.body')}</p>
        <ul className="passkey-prompt-points">
          <li>{t('auth.passkey.prompt.pointOne')}</li>
          <li>{t('auth.passkey.prompt.pointTwo')}</li>
        </ul>
        {error ? <p className="passkey-prompt-error" role="alert">{error}</p> : null}
        <Button className="passkey-prompt-primary" onClick={() => void create()} disabled={busy}>
          {busy ? t('auth.passkey.prompt.creating') : t('auth.passkey.prompt.create')}
        </Button>
        <Button className="passkey-prompt-secondary" variant="outlined" onClick={skip} disabled={busy}>
          {t('auth.passkey.prompt.skip')}
        </Button>
        <label className="passkey-prompt-optout">
          <input
            type="checkbox"
            checked={dontAsk}
            onChange={(event) => {
              const checked = event.target.checked;
              setDontAsk(checked);
              if (accountId) {
                if (checked) {
                  localStorage.setItem(dismissKey(accountId), '1');
                } else {
                  localStorage.removeItem(dismissKey(accountId));
                }
              }
            }}
          />
          {t('auth.passkey.prompt.dontAsk')}
        </label>
      </section>
    </div>
  );
}
