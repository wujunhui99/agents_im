import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Fingerprint, KeyRound, ScanFace, ShieldCheck } from 'lucide-react';
import { createApiClient } from '../api/client';
import { fetchFeatureFlags } from '../api/features';
import { createPasskeyApi } from '../api/passkey';
import { readStoredSession } from '../auth/session';
import { Button } from './ui/Button';
import { Modal } from './ui/Modal';
import { useI18n } from '../i18n';
import { isPasskeyCancelled, isPasskeySupported, runPasskeyRegistration } from '../utils/passkey';
import { detectPasskeyDeviceName } from '../utils/deviceName';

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
 *
 * `evaluatedRef` makes the one-shot marker immune to React StrictMode's
 * double effect invocation: the marker is consumed only once per mount.
 */
export function PasskeyLoginPrompt() {
  const { t, translateError } = useI18n();
  const session = readStoredSession();
  const accountId = session?.user.userId ?? '';
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dontAsk, setDontAsk] = useState(false);
  const [error, setError] = useState('');
  const evaluatedRef = useRef(false);
  const mountedRef = useRef(true);
  const createButtonRef = useRef<HTMLButtonElement | null>(null);
  const api = useMemo(
    () => createPasskeyApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (evaluatedRef.current) {
      return;
    }
    evaluatedRef.current = true;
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
    fetchFeatureFlags()
      .then(async (flags) => {
        // mountedRef (not a per-effect flag) survives StrictMode's simulated
        // effect cleanup, so the one-shot prompt still resolves after remount.
        if (!mountedRef.current || flags.passkey_enabled !== true) {
          return;
        }
        try {
          const data = await api.list();
          if (mountedRef.current && data.credentials.length === 0) {
            setVisible(true);
          }
        } catch {
          // Login must never be blocked by a prompt failure.
        }
      })
      .catch(() => undefined);
  }, [accountId, api]);

  const skip = useCallback(() => {
    // Skip only hides this appearance; the next real login may offer it again
    // unless "don't ask again" was checked.
    setVisible(false);
  }, []);

  const create = useCallback(async () => {
    if (busy) {
      return;
    }
    setBusy(true);
    setError('');
    try {
      await runPasskeyRegistration(api, detectPasskeyDeviceName());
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

  return (
    <Modal
      open={visible}
      title={t('auth.passkey.prompt.title')}
      description={t('auth.passkey.prompt.body')}
      closeLabel={t('common.action.close')}
      onClose={skip}
      className="passkey-prompt-modal"
      initialFocusRef={createButtonRef}
      footer={
        <div className="passkey-prompt-actions">
          <Button
            ref={createButtonRef}
            className="passkey-prompt-primary"
            onClick={() => void create()}
            loading={busy}
          >
            {busy ? t('auth.passkey.prompt.creating') : t('auth.passkey.prompt.create')}
          </Button>
          <Button variant="outlined" className="passkey-prompt-secondary" onClick={skip} disabled={busy}>
            {t('auth.passkey.prompt.skip')}
          </Button>
        </div>
      }
    >
      <div className="passkey-prompt-hero" aria-hidden="true">
        <span className="passkey-prompt-icon"><KeyRound size={22} /></span>
        <span className="passkey-prompt-icon"><Fingerprint size={22} /></span>
        <span className="passkey-prompt-icon"><ScanFace size={22} /></span>
        <span className="passkey-prompt-shield"><ShieldCheck size={30} /></span>
      </div>
      <ul className="passkey-prompt-points">
        <li>{t('auth.passkey.prompt.pointOne')}</li>
        <li>{t('auth.passkey.prompt.pointTwo')}</li>
      </ul>
      {error ? <p className="passkey-prompt-error" role="alert">{error}</p> : null}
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
    </Modal>
  );
}
