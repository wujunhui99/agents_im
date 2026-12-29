import {
  ArrowRight,
  CircleAlert,
  Clock,
  Eye,
  EyeOff,
  KeyRound,
  Lock,
  Mail,
  ShieldCheck,
  UserRound,
} from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { Brand } from '../components/Brand';
import { Field, TextInput } from '../components/Field';
import { SiteLegal } from '../components/SiteLegal';
import { Link, useLocation, useNavigate } from '../router';
import { describeAuthError } from '../utils/errors';
import { isValidEmail } from '../utils/validation';

type LoginMethod = 'password' | 'code';
type FieldErrors = {
  email?: string;
  password?: string;
  displayName?: string;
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
  const {
    notice,
    clearNotice,
    passwordLogin,
    requestLoginCode,
    codeLogin,
    requestRegisterCode,
    register,
  } = useAuth();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const mode: 'login' | 'register' =
    pathname.replace(/\/+$/, '') === '/register' ? 'register' : 'login';

  const [method, setMethod] = useState<LoginMethod>('password');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [code, setCode] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const [codeNotice, setCodeNotice] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const codeEmailRef = useRef('');

  useEffect(() => {
    if (cooldown <= 0) {
      return;
    }
    const timer = window.setTimeout(() => setCooldown((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [cooldown]);

  const resetForModeSwitch = () => {
    if (submitting) {
      return;
    }
    setMethod('password');
    setPassword('');
    setCode('');
    setCooldown(0);
    setCodeNotice(null);
    setFormError(null);
    setFieldErrors({});
    setShowPassword(false);
    codeEmailRef.current = '';
    clearNotice();
  };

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
      const result =
        mode === 'register' ? await requestRegisterCode(trimmed) : await requestLoginCode(trimmed);
      const minutes = Number(result.expire_minutes) > 0 ? Number(result.expire_minutes) : 10;
      codeEmailRef.current = trimmed;
      setCooldown(Math.max(1, Math.round(minutes * 60)));
      setCodeNotice(
        `验证码已发送至 ${result.email || trimmed}，${minutes} 分钟内有效。请查收邮箱（包括垃圾邮件箱）。`,
      );
    } catch (error) {
      setFormError(
        describeAuthError(error, mode === 'register' ? 'registerCode' : 'requestLoginCode'),
      );
    } finally {
      setSendingCode(false);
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
    if (mode === 'register') {
      if (!displayName.trim()) {
        nextErrors.displayName = '请输入显示名称。';
      }
      if (!code.trim()) {
        nextErrors.code = '请输入邮箱验证码。';
      }
      if (!password) {
        nextErrors.password = '请设置登录密码。';
      }
    } else if (method === 'password') {
      if (!password) {
        nextErrors.password = '请输入密码。';
      }
    } else if (!code.trim()) {
      nextErrors.code = '请输入邮箱验证码。';
    }
    if (Object.keys(nextErrors).length > 0) {
      setFieldErrors(nextErrors);
      setFormError(null);
      return;
    }
    const usesCode = mode === 'register' || method === 'code';
    if (usesCode && codeEmailRef.current && codeEmailRef.current !== trimmedEmail) {
      setFieldErrors({ ...nextErrors, code: '邮箱已变更，请重新获取验证码。' });
      return;
    }
    setFieldErrors({});
    setFormError(null);
    clearNotice();
    setSubmitting(true);
    try {
      if (mode === 'register') {
        await register({
          email: trimmedEmail,
          email_verification_code: code.trim(),
          password,
          display_name: displayName.trim(),
        });
      } else if (method === 'code') {
        await codeLogin(trimmedEmail, code.trim());
      } else {
        await passwordLogin(trimmedEmail, password);
      }
      // On success AuthProvider stores the session and the app switches to
      // the dashboard; auth pages always land on `/` after login.
    } catch (error) {
      const context =
        mode === 'register' ? 'register' : method === 'password' ? 'password' : 'code';
      setFormError(describeAuthError(error, context));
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
                  <small>每 Agent 免费 2 个；额外 $0.20 / 个 / 年，一次性年付。</small>
                </span>
              </li>
            </ul>
          </div>
          <figure className="auth__postcard" aria-hidden="true">
            <img
              src="/agent-mail-hero.webp"
              alt=""
              width={1024}
              height={1024}
              decoding="async"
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
              <p className="eyebrow">{mode === 'login' ? 'WELCOME BACK' : 'CREATE ACCOUNT'}</p>
              <h2>{mode === 'login' ? '欢迎回来' : '创建你的账号'}</h2>
              <p>
                {mode === 'login'
                  ? '登录后管理你配对的 Agent 邮箱。'
                  : '用邮箱注册，随后即可管理 Agent 邮箱。'}
              </p>
            </div>

            <section className="auth__pricing" aria-labelledby="auth-pricing-title">
              <div className="auth__pricing-head">
                <h3 id="auth-pricing-title">公开定价</h3>
                <a href="/pricing.html">查看完整定价</a>
              </div>
              <ul className="auth__pricing-list">
                <li>2 个免费邮箱 / Agent</li>
                <li>额外 $0.20 / 个 / 年</li>
                <li>最低 20 个 = $4.00 / 年</li>
                <li>一次性年付，不自动续费</li>
              </ul>
            </section>

            <nav className="segmented" aria-label="登录或注册">
              <Link
                to="/login"
                className={`segmented__item${mode === 'login' ? ' segmented__item--active' : ''}`}
                aria-current={mode === 'login' ? 'page' : undefined}
                onClick={resetForModeSwitch}
              >
                登录
              </Link>
              <Link
                to="/register"
                className={`segmented__item${mode === 'register' ? ' segmented__item--active' : ''}`}
                aria-current={mode === 'register' ? 'page' : undefined}
                onClick={resetForModeSwitch}
              >
                注册
              </Link>
            </nav>

            {mode === 'login' ? (
              <div className="auth__methods" role="group" aria-label="登录方式">
                <button
                  type="button"
                  className={`auth__method${method === 'password' ? ' auth__method--active' : ''}`}
                  aria-pressed={method === 'password'}
                  onClick={() => {
                    setMethod('password');
                    setFormError(null);
                    setFieldErrors({});
                    clearNotice();
                  }}
                >
                  密码登录
                </button>
                <button
                  type="button"
                  className={`auth__method${method === 'code' ? ' auth__method--active' : ''}`}
                  aria-pressed={method === 'code'}
                  onClick={() => {
                    setMethod('code');
                    setFormError(null);
                    setFieldErrors({});
                    clearNotice();
                  }}
                >
                  验证码登录
                </button>
              </div>
            ) : null}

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

              {mode === 'register' ? (
                <Field id="display_name" label="显示名称" error={fieldErrors.displayName}>
                  <TextInput
                    id="display_name"
                    name="display_name"
                    autoComplete="nickname"
                    placeholder="例如：Junhui"
                    value={displayName}
                    onChange={(event) => setDisplayName(event.target.value)}
                    icon={UserRound}
                    invalid={Boolean(fieldErrors.displayName)}
                    aria-describedby={fieldErrors.displayName ? 'display_name-error' : undefined}
                  />
                </Field>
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

              {mode === 'register' || method === 'code' ? (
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
              ) : null}

              {mode === 'register' || method === 'password' ? (
                <Field
                  id="password"
                  label={mode === 'register' ? '设置密码' : '密码'}
                  error={fieldErrors.password}
                  hint={mode === 'register' ? '请妥善保存密码，它仅用于登录 Agent Mail。' : undefined}
                >
                  <div className="password-field">
                    <TextInput
                      id="password"
                      name="password"
                      type={showPassword ? 'text' : 'password'}
                      autoComplete={mode === 'register' ? 'new-password' : 'current-password'}
                      placeholder="输入密码"
                      value={password}
                      onChange={(event) => setPassword(event.target.value)}
                      icon={Lock}
                      invalid={Boolean(fieldErrors.password)}
                      aria-describedby={
                        fieldErrors.password
                          ? 'password-error'
                          : mode === 'register'
                            ? 'password-hint'
                            : undefined
                      }
                    />
                    <button
                      type="button"
                      className="password-field__toggle"
                      onClick={() => setShowPassword((value) => !value)}
                      aria-label={showPassword ? '隐藏密码' : '显示密码'}
                      aria-pressed={showPassword}
                    >
                      {showPassword ? (
                        <EyeOff size={16} aria-hidden="true" />
                      ) : (
                        <Eye size={16} aria-hidden="true" />
                      )}
                    </button>
                  </div>
                </Field>
              ) : null}

              <button
                type="submit"
                className="btn btn--primary btn--lg btn--block auth__submit"
                disabled={submitting}
              >
                {submitting ? (
                  <>
                    <span className="spinner" aria-hidden="true" />
                    {mode === 'register' ? '正在创建账号…' : '正在登录…'}
                  </>
                ) : (
                  <>
                    {mode === 'register' ? '创建账号' : '登录'}
                    <ArrowRight size={16} aria-hidden="true" />
                  </>
                )}
              </button>
            </form>

            <p className="auth__switch">
              {mode === 'login' ? '还没有账号？' : '已经有账号？'}
              <button
                type="button"
                className="text-link"
                onClick={() => {
                  if (submitting) {
                    return;
                  }
                  resetForModeSwitch();
                  navigate(mode === 'login' ? '/register' : '/login');
                }}
              >
                {mode === 'login' ? '立即注册' : '返回登录'}
              </button>
            </p>
          </div>

          <footer className="auth__footer">
            <p className="auth__legal">
              <ShieldCheck size={14} aria-hidden="true" />
              <span>仅支持人类邮箱账号登录 · 登录态只保存在此浏览器的独立存储中</span>
            </p>
            <SiteLegal />
          </footer>
        </section>
      </div>
    </div>
  );
}
