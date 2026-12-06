import { useEffect, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { authErrorMessage } from '../auth/AuthContext';
import { ApiError } from '../api/client';
import { Avatar } from '../components/ui/Avatar';

export type OAuthCompleteMessages = Record<string, string>;

export function oauthLoginErrorMessage(
  code: string | null | undefined,
  messages: OAuthCompleteMessages,
  providerName: string,
): string {
  if (!code) {
    return '';
  }
  return messages[code] ?? `${providerName} 登录失败，请重试`;
}

type OAuthCompletePageProps = {
  providerName: string;
  completeLogin(code: string): Promise<unknown>;
  errorMessages: OAuthCompleteMessages;
};

// The callback issues a 256-bit base64url login code (43 characters today).
// Reject obviously malformed values locally so a truncated or hand-edited URL
// shows a readable error instead of a pointless exchange request. The upper
// bound mirrors the server's 512-byte limit; the lower bound is deliberately
// loose so a future server-side length change does not break the page.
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
      setError(`缺少登录凭证，请重新使用 ${providerName} 登录`);
      return;
    }
    if (!LOGIN_CODE_PATTERN.test(code)) {
      setError(`登录凭证无效，请重新使用 ${providerName} 登录`);
      return;
    }

    completeLogin(code)
      .then(() => {
        window.history.replaceState({}, '', '/');
      })
      .catch((caughtError) => {
        if (caughtError instanceof ApiError && caughtError.status === 401) {
          setError(`登录凭证已过期，请重新使用 ${providerName} 登录`);
          return;
        }
        setError(authErrorMessage(caughtError));
      });
  }, [completeLogin, errorMessages, providerName]);

  return (
    <main className="app-shell auth-app-shell" aria-label={`${providerName} 登录`}>
      <section className="phone-frame auth-frame">
        <div className="auth-hero">
          <Avatar label={<ShieldCheck size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">Agents IM</p>
            <h1>{providerName} 登录</h1>
          </div>
        </div>

        <div className="auth-complete">
          {error ? (
            <>
              <p className="auth-error" role="alert">
                {error}
              </p>
              <a className="auth-oauth-button" href="/">
                返回登录页
              </a>
            </>
          ) : (
            <p className="auth-hint" role="status">
              正在完成 {providerName} 登录…
            </p>
          )}
        </div>
      </section>
    </main>
  );
}
