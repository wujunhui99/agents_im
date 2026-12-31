import { useEffect, useState, type FormEvent } from 'react';
import { ShieldCheck } from 'lucide-react';
import { ConsoleAuthError, useAuth } from '../auth/AuthContext';
import { useI18n } from '../i18n';
import { maskEmail } from '../utils/format';

type FieldErrors = Partial<Record<'email' | 'code' | 'password', string>>;
type LoginMethod = 'password' | 'code';

function isLikelyEmail(value: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value.trim());
}

export function LoginPage() {
  const { t, translateError } = useI18n();
  const { noticeKey, clearNotice, requestLoginCode, loginWithEmailCode, loginWithPassword } = useAuth();
  const [method, setMethod] = useState<LoginMethod>('password');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [error, setError] = useState('');
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [feedback, setFeedback] = useState<{ kind: 'error' | 'success'; message: string } | null>(null);
  const [sending, setSending] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [resendIn, setResendIn] = useState(0);

  useEffect(() => {
    document.title = t('console.login.title');
  }, [t]);

  useEffect(() => {
    if (resendIn <= 0) {
      return;
    }
    const timer = window.setTimeout(() => setResendIn((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [resendIn]);

  function switchMethod(next: LoginMethod) {
    setMethod(next);
    setError('');
    clearNotice();
    setFeedback(null);
    setFieldErrors({});
  }

  async function handleSendCode() {
    setError('');
    clearNotice();
    setFeedback(null);
    const trimmed = email.trim();
    if (!trimmed) {
      setFeedback({ kind: 'error', message: t('console.error.emailRequiredForCode') });
      return;
    }
    if (!isLikelyEmail(trimmed)) {
      setFeedback({ kind: 'error', message: t('console.error.emailInvalid') });
      return;
    }
    setSending(true);
    try {
      const result = await requestLoginCode(trimmed);
      setFeedback({
        kind: 'success',
        message: t('console.code.sent', {
          email: maskEmail(result.email),
          minutes: result.expire_minutes,
        }),
      });
      setResendIn(60);
    } catch (caughtError) {
      setFeedback({
        kind: 'error',
        message: translateError(caughtError, 'console.error.codeSendFailed', 'auth'),
      });
    } finally {
      setSending(false);
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    clearNotice();
    const nextErrors: FieldErrors = {};
    if (!email.trim()) {
      nextErrors.email = t('console.error.emailRequired');
    } else if (!isLikelyEmail(email)) {
      nextErrors.email = t('console.error.emailInvalid');
    }
    if (method === 'password') {
      if (!password.trim()) {
        nextErrors.password = t('console.error.passwordRequired');
      }
    } else if (!/^\d{6}$/.test(code.trim())) {
      nextErrors.code = t('console.error.codeFormat');
    }
    setFieldErrors(nextErrors);
    if (Object.keys(nextErrors).length > 0) {
      return;
    }

    setSubmitting(true);
    try {
      if (method === 'password') {
        await loginWithPassword(email, password);
      } else {
        await loginWithEmailCode(email, code);
      }
    } catch (caughtError) {
      if (caughtError instanceof ConsoleAuthError && caughtError.code === 'NOT_ADMIN') {
        setError(t('console.error.notAdmin'));
      } else {
        setError(translateError(caughtError, 'console.error.requestFailed', 'auth'));
      }
    } finally {
      setSubmitting(false);
    }
  }

  const codeButtonLabel = sending
    ? t('console.action.sending')
    : resendIn > 0
      ? t('console.action.resendIn', { seconds: resendIn })
      : t('console.action.sendCode');

  return (
    <main className="console-login-shell" aria-label={t('console.page.aria')}>
      <section className="console-login-card">
        <header className="console-login-header">
          <span className="console-login-mark" aria-hidden="true">
            <ShieldCheck size={28} />
          </span>
          <div>
            <p className="console-login-kicker">{t('console.brand.kicker')}</p>
            <h1>{t('console.login.title')}</h1>
            <p className="console-login-description">{t('console.login.description')}</p>
          </div>
        </header>

        <form className="console-login-form" onSubmit={handleSubmit} noValidate>
          <div className="console-field">
            <label htmlFor="console-email">{t('console.field.email')}</label>
            <input
              id="console-email"
              type="email"
              autoComplete="email"
              value={email}
              onChange={(event) => {
                setEmail(event.target.value);
                setPassword('');
                setCode('');
                setFeedback(null);
                setFieldErrors((current) => ({
                  ...current,
                  email: undefined,
                  password: undefined,
                  code: undefined,
                }));
                setResendIn(0);
              }}
              aria-invalid={fieldErrors.email ? true : undefined}
              aria-describedby={fieldErrors.email ? 'console-email-error' : undefined}
              required
            />
            {fieldErrors.email ? (
              <p id="console-email-error" className="console-field-error" role="alert">
                {fieldErrors.email}
              </p>
            ) : null}
          </div>

          <div className="console-login-methods" role="tablist" aria-label={t('console.login.methodAria')}>
            <button
              type="button"
              role="tab"
              id="console-method-password"
              aria-selected={method === 'password'}
              aria-controls="console-login-panel"
              className={method === 'password' ? 'console-login-method is-active' : 'console-login-method'}
              onClick={() => switchMethod('password')}
            >
              {t('console.login.methodPassword')}
            </button>
            <button
              type="button"
              role="tab"
              id="console-method-code"
              aria-selected={method === 'code'}
              aria-controls="console-login-panel"
              className={method === 'code' ? 'console-login-method is-active' : 'console-login-method'}
              onClick={() => switchMethod('code')}
            >
              {t('console.login.methodCode')}
            </button>
          </div>

          <div
            id="console-login-panel"
            role="tabpanel"
            aria-labelledby={method === 'password' ? 'console-method-password' : 'console-method-code'}
          >
            {method === 'password' ? (
              <div className="console-field">
                <label htmlFor="console-password">{t('console.field.password')}</label>
                <input
                  id="console-password"
                  type="password"
                  autoComplete="current-password"
                  value={password}
                  onChange={(event) => {
                    setPassword(event.target.value);
                    setFieldErrors((current) => ({ ...current, password: undefined }));
                  }}
                  aria-invalid={fieldErrors.password ? true : undefined}
                  aria-describedby={fieldErrors.password ? 'console-password-error' : undefined}
                  required
                />
                {fieldErrors.password ? (
                  <p id="console-password-error" className="console-field-error" role="alert">
                    {fieldErrors.password}
                  </p>
                ) : null}
              </div>
            ) : (
              <div className="console-login-code-panel">
                <button
                  type="button"
                  className="console-secondary-button"
                  onClick={handleSendCode}
                  disabled={sending || resendIn > 0}
                >
                  {codeButtonLabel}
                </button>

                {feedback ? (
                  <p
                    className={feedback.kind === 'error' ? 'console-error' : 'console-success'}
                    role={feedback.kind === 'error' ? 'alert' : 'status'}
                  >
                    {feedback.message}
                  </p>
                ) : null}

                <div className="console-field">
                  <label htmlFor="console-code">{t('console.field.code')}</label>
                  <input
                    id="console-code"
                    type="text"
                    inputMode="numeric"
                    pattern="[0-9]*"
                    maxLength={6}
                    autoComplete="one-time-code"
                    value={code}
                    onChange={(event) => {
                      setCode(event.target.value.replace(/\D/g, '').slice(0, 6));
                      setFieldErrors((current) => ({ ...current, code: undefined }));
                    }}
                    aria-invalid={fieldErrors.code ? true : undefined}
                    aria-describedby={fieldErrors.code ? 'console-code-error' : undefined}
                    required
                  />
                  {fieldErrors.code ? (
                    <p id="console-code-error" className="console-field-error" role="alert">
                      {fieldErrors.code}
                    </p>
                  ) : null}
                </div>
              </div>
            )}
          </div>

          {noticeKey ? (
            <p className="console-error" role="alert">
              {t(noticeKey)}
            </p>
          ) : null}
          {error ? (
            <p className="console-error" role="alert">
              {error}
            </p>
          ) : null}

          <button type="submit" className="console-primary-button" disabled={submitting}>
            {submitting ? t('console.action.pleaseWait') : t('console.action.login')}
          </button>
        </form>
      </section>
    </main>
  );
}

export default LoginPage;
