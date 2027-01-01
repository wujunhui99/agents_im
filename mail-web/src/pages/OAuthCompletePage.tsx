import { useEffect, useRef, useState } from 'react';
import { CircleAlert, ShieldCheck } from 'lucide-react';
import { useAuth } from '../auth/AuthContext';
import type { OAuthProvider, SocialExchangeRequest } from '../api';
import { safeReturnOrigin } from '../auth/sso';
import { useI18n, type TranslationKey } from '../i18n';
import { useNavigate } from '../router';
import { describeAuthError } from '../utils/errors';

// Provider codes and states are opaque; the server enforces the same bound.
const MAX_CREDENTIAL_LENGTH = 512;

const ERROR_KEYS: Record<string, TranslationKey> = {
  access_denied: 'oauth.error.accessDenied',
  invalid_request: 'oauth.error.invalidRequest',
  invalid_state: 'oauth.error.invalidState',
  unavailable: 'oauth.error.unavailable',
  google_unavailable: 'oauth.error.unavailable',
  github_unavailable: 'oauth.error.unavailable',
  invalid_token: 'oauth.error.invalidToken',
  email_unverified: 'oauth.error.emailUnverified',
  account_conflict: 'oauth.error.accountConflict',
  login_failed: 'oauth.error.loginFailed',
  server_error: 'oauth.error.unavailable',
};

const PROVIDER_LABEL: Record<OAuthProvider, string> = {
  google: 'Google',
  github: 'GitHub',
};

export function OAuthCompletePage({ provider }: { provider: OAuthProvider }) {
  const { completeOAuthLogin } = useAuth();
  const { t, locale } = useI18n();
  const navigate = useNavigate();
  const started = useRef(false);
  const [error, setError] = useState('');
  const providerLabel = PROVIDER_LABEL[provider];
  const errorForCode = (errorCode: string) => {
    const key = ERROR_KEYS[errorCode];
    return key ? t(key) : t('oauth.error.providerFailed', { provider: providerLabel });
  };

  useEffect(() => {
    // StrictMode runs effects twice in development; the exchange is single-use
    // because it consumes the server-side state, so only the first invocation
    // may call the exchange endpoint.
    if (started.current) {
      return;
    }
    started.current = true;

    const params = new URLSearchParams(window.location.search);
    const errorCode = (params.get('error') ?? '').trim();
    const code = (params.get('code') ?? '').trim();
    const state = (params.get('state') ?? '').trim();
    // Remove the one-time code/state from the address bar and history entry
    // before any async work so it cannot leak through a refresh or referrer.
    window.history.replaceState({}, '', `${window.location.pathname}${window.location.hash}`);

    if (!state) {
      setError(
        errorCode
          ? errorForCode(errorCode)
          : t('oauth.error.missingCredential', { provider: providerLabel }),
      );
      return;
    }
    if (!code && !errorCode) {
      setError(t('oauth.error.missingCredential', { provider: providerLabel }));
      return;
    }
    if (
      code.length > MAX_CREDENTIAL_LENGTH ||
      state.length > MAX_CREDENTIAL_LENGTH ||
      errorCode.length > MAX_CREDENTIAL_LENGTH
    ) {
      setError(t('oauth.error.invalidToken'));
      return;
    }

    const request: SocialExchangeRequest = {
      code,
      state,
      ...(errorCode ? { error: errorCode } : {}),
    };
    completeOAuthLogin(provider, request)
      .then((result) => {
        if (errorCode) {
          setError(errorForCode(errorCode));
          return;
        }
        const returnOrigin = safeReturnOrigin(result.returnOrigin, window.location.origin);
        if (returnOrigin) {
          window.location.assign(returnOrigin);
          return;
        }
        navigate('/', { replace: true });
      })
      .catch((caughtError) => {
        if (errorCode) {
          setError(errorForCode(errorCode));
          return;
        }
        setError(describeAuthError(caughtError, 'oauth', locale));
      });
  }, [completeOAuthLogin, locale, navigate, provider, providerLabel, t]);

  return (
    <main className="auth">
      <section className="auth__panel" aria-label={t('oauth.aria', { provider: providerLabel })}>
        <div className="auth__form-wrap">
          <div className="auth__heading">
            <p className="eyebrow">SIGNING IN</p>
            <h1>{t('oauth.heading', { provider: providerLabel })}</h1>
          </div>
          {error ? (
            <div className="alert alert--error" role="alert">
              <CircleAlert size={16} aria-hidden="true" />
              <span>{error}</span>
            </div>
          ) : (
            <p className="auth__hint" role="status">
              <ShieldCheck size={14} aria-hidden="true" /> {t('oauth.completing')}
            </p>
          )}
          {error ? (
            <a className="btn btn--secondary btn--block" href="/login">
              {t('oauth.backToLogin')}
            </a>
          ) : null}
        </div>
      </section>
    </main>
  );
}
