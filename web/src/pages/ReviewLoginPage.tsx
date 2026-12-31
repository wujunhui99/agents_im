import { useEffect, useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { loginReturnTo } from '../auth/returnTo';
import { Button } from '../components/ui/Button';
import { TextField } from '../components/ui/TextField';
import { useI18n } from '../i18n';

type ReviewLoginPageProps = {
  /** Overridable navigation for tests; defaults to a full-page redirect. */
  navigate?: (target: string) => void;
};

/** Safe post-login target: the existing return_to helper (authorize path only)
 *  or the app root. Never an arbitrary external URL. */
export function reviewerRedirectTarget(
  search: string = window.location.search,
  origin: string = window.location.origin,
): string {
  return loginReturnTo(search, origin) ?? '/';
}

/**
 * Dedicated env-gated reviewer password login page (issue #796). It is not
 * linked from normal login UI; reviewers receive /review-login directly.
 * On success it persists the normal browser session and redirects safely.
 */
export function ReviewLoginPage({ navigate = (target) => window.location.assign(target) }: ReviewLoginPageProps = {}) {
  const { loginReviewer } = useAuth();
  const { t, translateError } = useI18n();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    document.title = t('auth.review.title');
  }, [t]);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      setError(t('auth.review.error.emailRequired'));
      return;
    }
    if (!isLikelyEmail(trimmedEmail)) {
      setError(t('auth.error.emailInvalid'));
      return;
    }
    if (!password) {
      setError(t('auth.review.error.passwordRequired'));
      return;
    }
    setSubmitting(true);
    try {
      await loginReviewer(trimmedEmail, password);
      navigate(reviewerRedirectTarget());
    } catch (caughtError) {
      if (caughtError instanceof ApiError && caughtError.status === 429) {
        setError(t('auth.review.error.rateLimited'));
      } else if (
        caughtError instanceof ApiError &&
        (caughtError.status === 400 || caughtError.status === 401 || caughtError.status === 403)
      ) {
        // Generic message for disabled/mismatched/failed logins: never reveal
        // whether the account exists or whether review login is enabled.
        setError(t('auth.review.error.invalid'));
      } else {
        setError(translateError(caughtError, 'auth.review.error.generic'));
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <main className="app-shell auth-app-shell" aria-label={t('auth.review.pageAria')}>
      <section className="phone-frame auth-frame auth-frame-form">
        <div className="auth-hero">
          <img
            className="auth-hero-art"
            src="/favicon.svg"
            alt=""
            width={72}
            height={72}
            decoding="async"
          />
          <div className="auth-hero-copy">
            <p className="auth-kicker">{t('auth.brand.kicker')}</p>
            <h1>{t('auth.review.title')}</h1>
            <p className="auth-hint auth-hero-description">{t('auth.review.description')}</p>
          </div>
        </div>

        <form className="auth-form" onSubmit={handleSubmit} noValidate>
          <TextField
            id="review-login-email"
            label={t('auth.field.email')}
            value={email}
            onChange={(event) => {
              setEmail(event.target.value);
              setError('');
            }}
            type="email"
            autoComplete="email"
            required
            fieldClassName="auth-field"
          />
          <TextField
            id="review-login-password"
            label={t('auth.review.field.password')}
            value={password}
            onChange={(event) => {
              setPassword(event.target.value);
              setError('');
            }}
            type="password"
            autoComplete="current-password"
            required
            fieldClassName="auth-field"
          />
          {error ? (
            <p className="auth-error" role="alert">
              {error}
            </p>
          ) : null}
          <Button className="auth-submit" type="submit" loading={submitting} disabled={submitting}>
            {submitting ? t('auth.action.pleaseWait') : t('auth.action.login')}
          </Button>
        </form>
      </section>
    </main>
  );
}

function isLikelyEmail(value: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value.trim());
}
