import { ArrowRight, CircleAlert, Clock, KeyRound, Mail, ShieldCheck } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AGENTS_IM_WEB_ORIGIN, sharedLoginHref } from '../auth/sso';
import { mailRegisterHref } from '../utils/signupAttribution';
import { Brand } from '../components/Brand';
import { Field, TextInput } from '../components/Field';
import { SiteLegal } from '../components/SiteLegal';
import { useI18n, type TFunction } from '../i18n';
import { describeAuthError } from '../utils/errors';
import { isValidEmail } from '../utils/validation';

type FieldErrors = {
  email?: string;
  code?: string;
};

function emailError(value: string, t: TFunction): string | undefined {
  if (!value) {
    return t('validation.email.required');
  }
  if (!isValidEmail(value)) {
    return t('validation.email.invalid');
  }
  return undefined;
}

function formatCountdown(seconds: number): string {
  const safe = Math.max(0, Math.floor(seconds));
  return `${Math.floor(safe / 60)}:${String(safe % 60).padStart(2, '0')}`;
}

export function AuthPage() {
  const { notice, clearNotice, requestLoginCode, codeLogin, startOAuthLogin } = useAuth();
  const { t, locale } = useI18n();

  const [email, setEmail] = useState('');
  const [code, setCode] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const [codeNotice, setCodeNotice] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [oauthBusy, setOAuthBusy] = useState(false);
  const [oauthError, setOAuthError] = useState<string | null>(null);
  const codeEmailRef = useRef('');

  useEffect(() => {
    if (cooldown <= 0) {
      return;
    }
    const timer = window.setTimeout(() => setCooldown((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [cooldown]);

  const sendCode = async () => {
    if (sendingCode || cooldown > 0) {
      return;
    }
    const trimmed = email.trim();
    const emailProblem = emailError(trimmed, t);
    if (emailProblem) {
      setFieldErrors((previous) => ({ ...previous, email: emailProblem }));
      return;
    }
    setSendingCode(true);
    setFormError(null);
    setFieldErrors((previous) => ({ ...previous, email: undefined, code: undefined }));
    clearNotice();
    try {
      const result = await requestLoginCode(trimmed);
      const minutes = Number(result.expire_minutes) > 0 ? Number(result.expire_minutes) : 10;
      codeEmailRef.current = trimmed;
      setCooldown(Math.max(1, Math.round(minutes * 60)));
      setCodeNotice(
        t('auth.code.sent', { email: result.email || trimmed, minutes }),
      );
    } catch (error) {
      setFormError(describeAuthError(error, 'requestLoginCode', locale));
    } finally {
      setSendingCode(false);
    }
  };

  const startOAuth = async (provider: 'google' | 'github') => {
    if (oauthBusy) {
      return;
    }
    setOAuthError(null);
    setOAuthBusy(true);
    try {
      await startOAuthLogin(provider);
    } catch (error) {
      setOAuthError(describeAuthError(error, 'oauth', locale));
      setOAuthBusy(false);
    }
  };

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) {
      return;
    }
    const trimmedEmail = email.trim();
    const nextErrors: FieldErrors = {};
    const emailProblem = emailError(trimmedEmail, t);
    if (emailProblem) {
      nextErrors.email = emailProblem;
    }
    if (!code.trim()) {
      nextErrors.code = t('validation.code.required');
    }
    if (Object.keys(nextErrors).length > 0) {
      setFieldErrors(nextErrors);
      setFormError(null);
      return;
    }
    if (codeEmailRef.current && codeEmailRef.current !== trimmedEmail) {
      setFieldErrors({ ...nextErrors, code: t('validation.code.emailChanged') });
      return;
    }
    setFieldErrors({});
    setFormError(null);
    clearNotice();
    setSubmitting(true);
    try {
      await codeLogin(trimmedEmail, code.trim());
      // On success AuthProvider stores the session and the app switches to
      // the dashboard; auth pages always land on `/` after login.
    } catch (error) {
      setFormError(describeAuthError(error, 'code', locale));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="auth">
      <div className="auth__frame">
        <section className="auth__brand" aria-label={t('auth.brandAria')}>
          <Brand inverted />
          <div className="auth__brand-body">
            <p className="eyebrow eyebrow--inverted">MAIL.AGTIM.IO · HUMAN CONSOLE</p>
            <h1 className="auth__title">
              {t('auth.hero.titlePrefix')}
              <span>{t('auth.hero.titleAccent')}</span>
            </h1>
            <p className="auth__lead">{t('auth.hero.lead')}</p>

            <div className="auth__preview" aria-hidden="true">
              <div className="auth__preview-head">
                <span className="auth__preview-dots">
                  <span />
                  <span />
                  <span />
                </span>
                <span className="auth__preview-label mono">INBOX · LIVE</span>
              </div>
              <div className="auth__preview-item">
                <span className="auth__preview-avatar">R</span>
                <span className="auth__preview-text">
                  <strong>Research Inbox</strong>
                  <span className="mono">research@agtim.io</span>
                </span>
                <span className="auth__preview-badge">{t('auth.preview.unread')}</span>
              </div>
              <div className="auth__preview-lines">
                <span />
                <span />
              </div>
            </div>

            <ul className="auth__features">
              <li>
                <span className="auth__feature-no mono">01</span>
                <span>
                  <strong>{t('auth.feature1.title')}</strong>
                  <small>{t('auth.feature1.desc')}</small>
                </span>
              </li>
              <li>
                <span className="auth__feature-no mono">02</span>
                <span>
                  <strong>{t('auth.feature2.title')}</strong>
                  <small>{t('auth.feature2.desc')}</small>
                </span>
              </li>
              <li>
                <span className="auth__feature-no mono">03</span>
                <span>
                  <strong>{t('auth.feature3.title')}</strong>
                  <small>{t('auth.feature3.desc')}</small>
                </span>
              </li>
            </ul>
          </div>
          <figure className="auth__postcard" aria-hidden="true">
            <img
              src="/agent-mail-hero.webp"
              srcSet="/agent-mail-hero-256.webp 256w, /agent-mail-hero-512.webp 512w, /agent-mail-hero.webp 1024w"
              sizes="(max-width: 640px) 0px, 122px"
              alt=""
              width={1024}
              height={1024}
              decoding="async"
              loading="lazy"
              fetchPriority="low"
            />
          </figure>
        </section>

        <section className="auth__panel">
          <div className="auth__panel-top">
            <Brand />
            <span className="auth__panel-chip mono">HUMAN LOGIN</span>
          </div>

          <div className="auth__form-wrap">
            <div className="auth__heading">
              <p className="eyebrow">WELCOME BACK</p>
              <h2>{t('auth.welcome.title')}</h2>
              <p>{t('auth.welcome.desc')}</p>
            </div>

            <section className="auth__pricing" aria-labelledby="auth-pricing-title">
              <div className="auth__pricing-head">
                <h3 id="auth-pricing-title">{t('auth.pricing.title')}</h3>
                <a href="/pricing.html">{t('auth.pricing.full')}</a>
              </div>
              <ul className="auth__pricing-list">
                <li>{t('auth.pricing.freePool')}</li>
                <li>{t('auth.pricing.agtimPaid')}</li>
                <li>{t('auth.pricing.extra')}</li>
                <li>{t('auth.pricing.minimum')}</li>
                <li>{t('auth.pricing.oneTime')}</li>
              </ul>
            </section>

            <form className="auth__form" onSubmit={(event) => void submit(event)} noValidate>
              {notice ? (
                <div className="alert alert--warning" role="status">
                  <Clock size={16} aria-hidden="true" />
                  <span>{notice}</span>
                </div>
              ) : null}
              {formError ? (
                <div className="alert alert--error" role="alert">
                  <CircleAlert size={16} aria-hidden="true" />
                  <span>{formError}</span>
                </div>
              ) : null}

              <Field id="email" label={t('auth.field.email')} error={fieldErrors.email}>
                <TextInput
                  id="email"
                  name="email"
                  type="email"
                  inputMode="email"
                  autoComplete="email"
                  placeholder="you@example.com"
                  value={email}
                  onChange={(event) => setEmail(event.target.value)}
                  icon={Mail}
                  invalid={Boolean(fieldErrors.email)}
                  aria-describedby={fieldErrors.email ? 'email-error' : undefined}
                />
              </Field>

              <Field
                id="code"
                label={t('auth.field.code')}
                error={fieldErrors.code}
                hint={codeNotice ?? undefined}
              >
                <div className="auth__code-row">
                  <TextInput
                    id="code"
                    name="code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    placeholder={t('auth.field.codePlaceholder')}
                    value={code}
                    onChange={(event) => setCode(event.target.value)}
                    icon={KeyRound}
                    invalid={Boolean(fieldErrors.code)}
                    className="input--code"
                    aria-describedby={
                      fieldErrors.code ? 'code-error' : codeNotice ? 'code-hint' : undefined
                    }
                  />
                  <button
                    type="button"
                    className="btn btn--secondary auth__code-btn"
                    onClick={() => void sendCode()}
                    disabled={sendingCode || cooldown > 0}
                  >
                    {sendingCode ? <span className="spinner" aria-hidden="true" /> : null}
                    {sendingCode
                      ? t('auth.action.sending')
                      : cooldown > 0
                        ? formatCountdown(cooldown)
                        : t('auth.action.sendCode')}
                  </button>
                </div>
              </Field>

              <button
                type="submit"
                className="btn btn--primary btn--lg btn--block auth__submit"
                disabled={submitting}
              >
                {submitting ? (
                  <>
                    <span className="spinner" aria-hidden="true" />
                    {t('auth.action.signingIn')}
                  </>
                ) : (
                  <>
                    {t('auth.action.signIn')}
                    <ArrowRight size={16} aria-hidden="true" />
                  </>
                )}
              </button>
            </form>

            <div className="auth__oauth" aria-label={t('auth.oauth.aria')}>
              <div className="auth__divider" role="separator">
                {t('auth.oauth.divider')}
              </div>
              {oauthError ? (
                <div className="alert alert--error" role="alert">
                  <CircleAlert size={16} aria-hidden="true" />
                  <span>{oauthError}</span>
                </div>
              ) : null}
              <button
                type="button"
                className="auth__oauth-button"
                onClick={() => void startOAuth('google')}
                disabled={oauthBusy}
              >
                {t('auth.oauth.google')}
              </button>
              <button
                type="button"
                className="auth__oauth-button"
                onClick={() => void startOAuth('github')}
                disabled={oauthBusy}
              >
                {t('auth.oauth.github')}
              </button>
              <a className="auth__oauth-button auth__oauth-button--passkey" href={sharedLoginHref()}>
                {t('auth.oauth.passkey')}
              </a>
            </div>

            <p className="auth__switch">
              {t('auth.switch.prefix')}
              <a className="text-link" href={mailRegisterHref(AGENTS_IM_WEB_ORIGIN)}>
                {t('auth.switch.register')}
              </a>
            </p>
          </div>

          <footer className="auth__footer">
            <p className="auth__legal">
              <ShieldCheck size={14} aria-hidden="true" />
              <span>{t('auth.legal.note')}</span>
            </p>
            <SiteLegal />
          </footer>
        </section>
      </div>
    </div>
  );
}
