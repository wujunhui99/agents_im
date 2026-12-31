import { useEffect, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { ApiError } from '../api/client';
import { navigateBackAfterLogin } from '../auth/returnTo';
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
  completeLogin(code: string): Promise<unknown>;
  errorMessages: OAuthCompleteMessages;
};

// The callback issues a 256-bit base64url login code (43 characters today).
const LOGIN_CODE_PATTERN = /^[A-Za-z0-9_-]{32,512}$/;

function loginCodeFromLocation(): string {
  return (new URLSearchParams(window.location.search).get('code') ?? '').trim();
}

/**
 * Shared completion page for the social-login redirects. The callback issues a
 * one-time code (never a JWT) and redirects here; this page exchanges it for a
 * normal session and then returns to the app.
 */
export function OAuthCompletePage({ providerName, completeLogin, errorMessages }: OAuthCompletePageProps) {
  const { t, translateError } = useI18n();
  const started = useRef(false);
  const [error, setError] = useState('');

  useEffect(() => {
    // React StrictMode invokes effects twice in development; the login code is
    // single-use, so only the first invocation may call the exchange endpoint.
    if (started.current) {
      return;
    }
    started.current = true;

    const params = new URLSearchParams(window.location.search);
    const errorCode = params.get('error')?.trim();
    if (errorCode) {
      setError(oauthLoginErrorMessage(errorCode, errorMessages, providerName));
      return;
    }
    const code = loginCodeFromLocation();
    if (!code) {
      setError(t('oauth.complete.missing', { provider: providerName }));
      return;
    }
    if (!LOGIN_CODE_PATTERN.test(code)) {
      setError(t('oauth.complete.invalid', { provider: providerName }));
      return;
    }

    completeLogin(code)
      .then(() => {
        if (navigateBackAfterLogin()) {
          return;
        }
        window.history.replaceState({}, '', '/');
      })
      .catch((caughtError) => {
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
