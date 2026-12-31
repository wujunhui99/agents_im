import { useEffect, useRef, useState } from 'react';
import { CircleAlert, ShieldCheck } from 'lucide-react';
import { useAuth } from '../auth/AuthContext';
import type { OAuthProvider } from '../api';
import { describeAuthError } from '../utils/errors';

const LOGIN_CODE_PATTERN = /^[A-Za-z0-9_-]{32,512}$/;

const ERROR_MESSAGES: Record<string, string> = {
  access_denied: '已取消授权登录。',
  invalid_request: '登录请求无效，请重新登录。',
  invalid_state: '登录状态无效或已过期，请重新登录。',
  unavailable: '登录服务暂时不可用，请稍后重试。',
  google_unavailable: '登录服务暂时不可用，请稍后重试。',
  github_unavailable: '登录服务暂时不可用，请稍后重试。',
  invalid_token: '登录凭证无效，请重新登录。',
  email_unverified: '该邮箱未经验证，无法登录。',
  account_conflict: '该登录方式与现有账号冲突，请联系支持。',
  login_failed: '登录失败，请重试。',
  server_error: '登录服务暂时不可用，请稍后重试。',
};

const PROVIDER_LABEL: Record<OAuthProvider, string> = {
  google: 'Google',
  github: 'GitHub',
};

export function OAuthCompletePage({ provider }: { provider: OAuthProvider }) {
  const { completeOAuthLogin } = useAuth();
  const started = useRef(false);
  const [error, setError] = useState('');
  const providerLabel = PROVIDER_LABEL[provider];

  useEffect(() => {
    // StrictMode runs effects twice in development; the login code is
    // single-use, so only the first invocation may call the exchange endpoint.
    if (started.current) {
      return;
    }
    started.current = true;

    const params = new URLSearchParams(window.location.search);
    const errorCode = params.get('error')?.trim();
    if (errorCode) {
      setError(ERROR_MESSAGES[errorCode] ?? `${providerLabel} 登录失败，请重试。`);
      return;
    }
    const code = (params.get('code') ?? '').trim();
    if (!code) {
      setError(`缺少登录凭证，请重新使用 ${providerLabel} 登录。`);
      return;
    }
    if (!LOGIN_CODE_PATTERN.test(code)) {
      setError('登录凭证无效，请重新登录。');
      return;
    }
    completeOAuthLogin(provider, code)
      .then(() => {
        window.history.replaceState({}, '', '/');
      })
      .catch((caughtError) => {
        setError(describeAuthError(caughtError, 'oauth'));
      });
  }, [completeOAuthLogin, provider, providerLabel]);

  return (
    <main className="auth">
      <section className="auth__panel" aria-label={`${providerLabel} 登录`}>
        <div className="auth__form-wrap">
          <div className="auth__heading">
            <p className="eyebrow">SIGNING IN</p>
            <h1>正在使用 {providerLabel} 登录</h1>
          </div>
          {error ? (
            <div className="alert alert--error" role="alert">
              <CircleAlert size={16} aria-hidden="true" />
              <span>{error}</span>
            </div>
          ) : (
            <p className="auth__hint" role="status">
              <ShieldCheck size={14} aria-hidden="true" /> 正在完成登录，请稍候…
            </p>
          )}
          {error ? (
            <a className="btn btn--secondary btn--block" href="/login">
              返回登录页
            </a>
          ) : null}
        </div>
      </section>
    </main>
  );
}
