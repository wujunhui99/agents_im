import { useEffect, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { ApiError } from '../api/client';
import type { SocialExchangeRequest } from '../api/auth';
import {
  clearPendingLoginReturnTo,
  navigateBackAfterLogin,
  navigateToReturnOrigin,
  safeReturnOrigin,
} from '../auth/returnTo';
import { Avatar } from '../components/ui/Avatar';
import { useI18n } from '../i18n';

export type OAuthCompleteMessages = Record<string, string>;

export function oauthLoginErrorMessage(
  code: string | null | undefined,
  messages: OAuthCompleteMessages,
  providerName: string,
): string {
  if (!code) {
    return '';
  }
  return messages[code] ?? messages.default ?? `${providerName} 登录失败，请重试`;
}

type OAuthCompletePageProps = {
  providerName: string;
  completeLogin(input: SocialExchangeRequest): Promise<{ returnOrigin?: string } | void>;
  errorMessages: OAuthCompleteMessages;
};

// Provider codes and states are opaque; the server enforces the same bound.
const MAX_CREDENTIAL_LENGTH = 512;

/**
 * Shared completion page for the social-login redirects. The provider redirects
 * back here with code + state; this page strips the query from history, then
 * exchanges them (with the same-origin transaction cookie) for a normal
 * session and returns to the app.
 */
export function OAuthCompletePage({ providerName, completeLogin, errorMessages }: OAuthCompletePageProps) {
  const { t, translateError } = useI18n();
  const started = useRef(false);
  const [error, setError] = useState('');

  useEffect(() => {
    // React StrictMode invokes effects twice in development; the exchange is
    // single-use because it consumes the server-side state, so only the first
    // invocation may call the exchange endpoint.
    if (started.current) {
      return;
    }
    started.current = true;

    const params = new URLSearchParams(window.location.search);
    const errorCode = (params.get('error') ?? '').trim();
    const code = (params.get('code') ?? '').trim();
    const state = (params.get('state') ?? '').trim();
    // Drop the one-time code/state from the address bar and history entry
    // before any async work so it cannot leak through a refresh or referrer.
    window.history.replaceState({}, '', `${window.location.pathname}${window.location.hash}`);

    if (!state) {
      setError(
        errorCode ? oauthLoginErrorMessage(errorCode, errorMessages, providerName) : t('oauth.complete.missing', { provider: providerName }),
      );
      return;
    }
    if (!code && !errorCode) {
      setError(t('oauth.complete.missing', { provider: providerName }));
      return;
    }
    if (
      code.length > MAX_CREDENTIAL_LENGTH ||
      state.length > MAX_CREDENTIAL_LENGTH ||
      errorCode.length > MAX_CREDENTIAL_LENGTH
    ) {
      setError(t('oauth.complete.invalid', { provider: providerName }));
      return;
    }

    const request: SocialExchangeRequest = {
      code,
      state,
      ...(errorCode ? { error: errorCode } : {}),
    };
    completeLogin(request)
      .then((result) => {
        if (errorCode) {
          setError(oauthLoginErrorMessage(errorCode, errorMessages, providerName));
          return;
        }
        const returnOrigin = safeReturnOrigin(result?.returnOrigin, window.location.origin);
        if (returnOrigin) {
          clearPendingLoginReturnTo();
          navigateToReturnOrigin(returnOrigin);
          return;
        }
        if (navigateBackAfterLogin()) {
          return;
        }
        window.history.replaceState({}, '', '/');
      })
      .catch((caughtError) => {
        if (errorCode) {
          setError(oauthLoginErrorMessage(errorCode, errorMessages, providerName));
          return;
        }
        if (caughtError instanceof ApiError && caughtError.status === 401) {
          setError(t('oauth.complete.expired', { provider: providerName }));
          return;
        }
        setError(translateError(caughtError, 'auth.oauth.failed'));
      });
  }, [completeLogin, errorMessages, providerName, t]);

  return (
    <main className="app-shell auth-app-shell" aria-label={t('oauth.complete.aria', { provider: providerName })}>
      <section className="phone-frame auth-frame">
        <div className="auth-hero">
          <Avatar label={<ShieldCheck size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">{t('common.app.name')}</p>
            <h1>{t('oauth.complete.title', { provider: providerName })}</h1>
          </div>
        </div>

        <div className="auth-complete">
          {error ? (
            <>
              <p className="auth-error" role="alert">
                {error}
              </p>
              <a className="auth-oauth-button" href="/">
                {t('oauth.complete.back')}
              </a>
            </>
          ) : (
            <p className="auth-hint" role="status">
              {t('oauth.complete.pending', { provider: providerName })}
            </p>
          )}
        </div>
      </section>
    </main>
  );
}
