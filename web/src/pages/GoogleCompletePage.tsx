import { useEffect, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { authErrorMessage, useAuth } from '../auth/AuthContext';
import { ApiError } from '../api/client';
import { Avatar } from '../components/ui/Avatar';

const googleErrorMessages: Record<string, string> = {
  access_denied: '已取消 Google 授权',
  invalid_request: '登录请求不完整，请重新使用 Google 登录',
  invalid_state: '登录状态已过期或被重复使用，请重新登录',
  google_unavailable: 'Google 登录暂时不可用，请稍后重试',
  invalid_token: 'Google 返回的凭证无效，请重试',
  email_unverified: '该 Google 邮箱未经验证，无法用于登录',
  account_conflict: '该邮箱已绑定其他 Google 账号，请使用密码登录或联系管理员',
  login_failed: '登录失败，请稍后重试',
  server_error: '服务暂时不可用，请稍后重试',
};

export function googleLoginErrorMessage(code: string | null | undefined): string {
  if (!code) {
    return '';
  }
  return googleErrorMessages[code] ?? 'Google 登录失败，请重试';
}

export function GoogleCompletePage() {
  const { completeGoogleLogin } = useAuth();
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
    const errorCode = params.get('error');
    if (errorCode) {
      setError(googleLoginErrorMessage(errorCode));
      return;
    }
    const code = params.get('code');
    if (!code) {
      setError('缺少登录凭证，请重新使用 Google 登录');
      return;
    }

    completeGoogleLogin(code)
      .then(() => {
        window.history.replaceState({}, '', '/');
      })
      .catch((caughtError) => {
        if (caughtError instanceof ApiError && caughtError.status === 401) {
          setError('登录凭证已过期，请重新使用 Google 登录');
          return;
        }
        setError(authErrorMessage(caughtError));
      });
  }, [completeGoogleLogin]);

  return (
    <main className="app-shell auth-app-shell" aria-label="Google 登录">
      <section className="phone-frame auth-frame">
        <div className="auth-hero">
          <Avatar label={<ShieldCheck size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">Agents IM</p>
            <h1>Google 登录</h1>
          </div>
        </div>

        <div className="auth-complete">
          {error ? (
            <>
              <p className="auth-error" role="alert">
                {error}
              </p>
              <a className="auth-google-button" href="/">
                返回登录页
              </a>
            </>
          ) : (
            <p className="auth-hint" role="status">
              正在完成 Google 登录…
            </p>
          )}
        </div>
      </section>
    </main>
  );
}
