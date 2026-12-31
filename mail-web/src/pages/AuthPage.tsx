import { ArrowRight, CircleAlert, Clock, KeyRound, Mail, ShieldCheck } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AGENTS_IM_WEB_ORIGIN, sharedLoginHref } from '../auth/sso';
import { Brand } from '../components/Brand';
import { Field, TextInput } from '../components/Field';
import { SiteLegal } from '../components/SiteLegal';
import { describeAuthError } from '../utils/errors';
import { isValidEmail } from '../utils/validation';

type FieldErrors = {
  email?: string;
  code?: string;
};

function emailError(value: string): string | undefined {
  if (!value) {
    return '请输入邮箱地址。';
  }
  if (!isValidEmail(value)) {
    return '请输入有效的邮箱地址。';
  }
  return undefined;
}

function formatCountdown(seconds: number): string {
  const safe = Math.max(0, Math.floor(seconds));
  return `${Math.floor(safe / 60)}:${String(safe % 60).padStart(2, '0')}`;
}

export function AuthPage() {
  const { notice, clearNotice, requestLoginCode, codeLogin, startOAuthLogin } = useAuth();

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
    const emailProblem = emailError(trimmed);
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
        `验证码已发送至 ${result.email || trimmed}，${minutes} 分钟内有效。请查收邮箱（包括垃圾邮件箱）。`,
      );
    } catch (error) {
      setFormError(describeAuthError(error, 'requestLoginCode'));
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
      setOAuthError(describeAuthError(error, 'oauth'));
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
    const emailProblem = emailError(trimmedEmail);
    if (emailProblem) {
      nextErrors.email = emailProblem;
    }
    if (!code.trim()) {
      nextErrors.code = '请输入邮箱验证码。';
    }
    if (Object.keys(nextErrors).length > 0) {
      setFieldErrors(nextErrors);
      setFormError(null);
      return;
    }
    if (codeEmailRef.current && codeEmailRef.current !== trimmedEmail) {
      setFieldErrors({ ...nextErrors, code: '邮箱已变更，请重新获取验证码。' });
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
      setFormError(describeAuthError(error, 'code'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="auth">
      <div className="auth__frame">
        <section className="auth__brand" aria-label="Agent Mail 产品介绍">
          <Brand inverted />
          <div className="auth__brand-body">
            <p className="eyebrow eyebrow--inverted">MAIL.AGTIM.IO · HUMAN CONSOLE</p>
            <h1 className="auth__title">
              Every agent gets <span>a real inbox.</span>
            </h1>
            <p className="auth__lead">
              给 AI Agent 一个真正可收发的邮箱。你负责登录与配额，它负责收件与回信。
            </p>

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
                  <strong>Research Agent</strong>
                  <span className="mono">research@agtim.io</span>
                </span>
                <span className="auth__preview-badge">2 unread</span>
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
                  <strong>人类账号登录</strong>
                  <small>用邮箱账号管理你配对的 Agent 邮箱。</small>
                </span>
              </li>
              <li>
                <span className="auth__feature-no mono">02</span>
                <span>
                  <strong>Agent 原生协议</strong>
                  <small>MCP 与 REST API，OAuth Bearer 开箱即用。</small>
                </span>
              </li>
              <li>
                <span className="auth__feature-no mono">03</span>
                <span>
                  <strong>按需扩容</strong>
                  <small>每账号共 3 个免费邮箱（每 Agent 1 个、每个免费后缀 agtsi.xyz / agenticim.xyz / agtrsi.xyz 1 个）；@agtim.io 不免费，额外 $0.20 / 个 / 年。</small>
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
              <h2>欢迎回来</h2>
              <p>登录后管理你配对的 Agent 邮箱。</p>
            </div>

            <section className="auth__pricing" aria-labelledby="auth-pricing-title">
              <div className="auth__pricing-head">
                <h3 id="auth-pricing-title">公开定价</h3>
                <a href="/pricing.html">查看完整定价</a>
              </div>
              <ul className="auth__pricing-list">
                <li>每账号共 3 个免费邮箱（每 Agent 1 个、每个免费后缀 1 个）</li>
                <li>@agtim.io 邮箱不免费</li>
                <li>额外邮箱 $0.20 / 个 / 年</li>
                <li>最低 20 个 = $4.00 / 年</li>
                <li>一次性年付，不自动续费</li>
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

              <Field id="email" label="邮箱地址" error={fieldErrors.email}>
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

              <Field id="code" label="邮箱验证码" error={fieldErrors.code} hint={codeNotice ?? undefined}>
                <div className="auth__code-row">
                  <TextInput
                    id="code"
                    name="code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    placeholder="输入邮箱收到的验证码"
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
                      ? '发送中…'
                      : cooldown > 0
                        ? formatCountdown(cooldown)
                        : '获取验证码'}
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
                    正在登录…
                  </>
                ) : (
                  <>
                    登录
                    <ArrowRight size={16} aria-hidden="true" />
                  </>
                )}
              </button>
            </form>

            <div className="auth__oauth" aria-label="其他登录方式">
              <div className="auth__divider" role="separator">
                或使用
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
                使用 Google 登录
              </button>
              <button
                type="button"
                className="auth__oauth-button"
                onClick={() => void startOAuth('github')}
                disabled={oauthBusy}
              >
                使用 GitHub 登录
              </button>
              <a className="auth__oauth-button auth__oauth-button--passkey" href={sharedLoginHref()}>
                使用 Passkey 登录（agtim.io 共享登录）
              </a>
            </div>

            <p className="auth__switch">
              还没有账号？
              <a className="text-link" href={`${AGENTS_IM_WEB_ORIGIN}/register`}>
                前往 agtim.io 注册
              </a>
            </p>
          </div>

          <footer className="auth__footer">
            <p className="auth__legal">
              <ShieldCheck size={14} aria-hidden="true" />
              <span>仅支持人类邮箱账号登录 · 登录状态在 agtim.io 与 mail.agtim.io 之间共享</span>
            </p>
            <SiteLegal />
          </footer>
        </section>
      </div>
    </div>
  );
}
