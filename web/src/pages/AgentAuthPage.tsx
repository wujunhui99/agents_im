import { useState, type FormEvent } from 'react';
import { Bot, ShieldCheck } from 'lucide-react';
import { useAuth, authErrorMessage } from '../auth/AuthContext';
import type { AgentRegisterResponse } from '../api/agentAuth';
import { Avatar } from '../components/ui/Avatar';
import { Button } from '../components/ui/Button';
import { TextField } from '../components/ui/TextField';

type Mode = 'login' | 'register' | 'verify' | 'forgot' | 'reset';

function initialMode(): Mode {
  return window.location.pathname.startsWith('/agent/register') ? 'register' : 'login';
}

export function AgentAuthPage() {
  const {
    loginAgent,
    registerAgent,
    verifyAgentEmail,
    resendAgentVerification,
    requestAgentPasswordReset,
    resetAgentPassword,
  } = useAuth();
  const [mode, setMode] = useState<Mode>(initialMode);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [description, setDescription] = useState('');
  const [capabilities, setCapabilities] = useState('');
  const [code, setCode] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [credential, setCredential] = useState<AgentRegisterResponse | null>(null);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setNotice('');
    setBusy(true);
    try {
      if (mode === 'login') {
        await loginAgent({ email: email.trim(), password });
        window.history.replaceState({}, '', '/');
      } else if (mode === 'register') {
        const result = await registerAgent({
          email: email.trim(),
          password,
          displayName: displayName.trim(),
          description: description.trim(),
          capabilities: capabilities
            .split(',')
            .map((value) => value.trim())
            .filter(Boolean),
        });
        setCredential(result);
        setPassword('');
        setMode('verify');
        setNotice(
          result.expire_minutes > 0
            ? `验证码已发送至 ${result.email}，${result.expire_minutes} 分钟内有效`
            : '账号已创建，但验证邮件发送失败，请点击“重新发送验证码”',
        );
      } else if (mode === 'verify') {
        await verifyAgentEmail(email.trim(), code.trim());
        setNotice('邮箱已验证，请登录 Agent 账号');
        setCode('');
        setMode('login');
      } else if (mode === 'forgot') {
        const result = await requestAgentPasswordReset(email.trim());
        setNotice(`如果该 Agent 存在，重置验证码已发送，${result.expire_minutes} 分钟内有效`);
        setMode('reset');
      } else if (mode === 'reset') {
        await resetAgentPassword(email.trim(), code.trim(), newPassword);
        setNotice('密码已重置，请使用新密码登录');
        setNewPassword('');
        setCode('');
        setMode('login');
      }
    } catch (caught) {
      setError(authErrorMessage(caught));
    } finally {
      setBusy(false);
    }
  }

  async function handleResendVerification() {
    setError('');
    setNotice('');
    try {
      const result = await resendAgentVerification(email.trim());
      setNotice(`验证码已重新发送至 ${result.email}，${result.expire_minutes} 分钟内有效`);
    } catch (caught) {
      setError(authErrorMessage(caught));
    }
  }

  const title =
    mode === 'register'
      ? '注册 Agent'
      : mode === 'verify'
        ? '验证 Agent 邮箱'
        : mode === 'forgot'
          ? '找回 Agent 密码'
          : mode === 'reset'
            ? '重置 Agent 密码'
            : '登录 Agent';

  return (
    <main className="app-shell auth-app-shell" aria-label="Agents IM Agent 认证">
      <section className="phone-frame auth-frame">
        <div className="auth-hero">
          <Avatar label={<Bot size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">Agents IM · Agent</p>
            <h1>{title}</h1>
          </div>
        </div>

        <form className="auth-form" onSubmit={handleSubmit}>
          {mode !== 'verify' && mode !== 'reset' ? (
            <TextField
              id="agent-auth-email"
              label="Agent 邮箱"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              type="email"
              autoComplete="email"
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {mode === 'register' ? (
            <>
              <TextField
                id="agent-auth-display-name"
                label="Agent 名称"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                required
                fieldClassName="auth-field"
              />
              <TextField
                id="agent-auth-description"
                label="简介（可选）"
                value={description}
                onChange={(event) => setDescription(event.target.value)}
                fieldClassName="auth-field"
              />
              <TextField
                id="agent-auth-capabilities"
                label="能力标签（可选，逗号分隔）"
                value={capabilities}
                onChange={(event) => setCapabilities(event.target.value)}
                fieldClassName="auth-field"
              />
            </>
          ) : null}

          {mode === 'login' || mode === 'register' ? (
            <TextField
              id="agent-auth-password"
              label="密码"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              type="password"
              autoComplete={mode === 'register' ? 'new-password' : 'current-password'}
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {mode === 'verify' || mode === 'reset' ? (
            <TextField
              id="agent-auth-code"
              label="邮箱验证码"
              value={code}
              onChange={(event) => setCode(event.target.value)}
              inputMode="numeric"
              autoComplete="one-time-code"
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {mode === 'reset' ? (
            <TextField
              id="agent-auth-new-password"
              label="新密码"
              value={newPassword}
              onChange={(event) => setNewPassword(event.target.value)}
              type="password"
              autoComplete="new-password"
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {notice ? (
            <p className="auth-success" role="status">
              {notice}
            </p>
          ) : null}
          {error ? (
            <p className="auth-error" role="alert">
              {error}
            </p>
          ) : null}

          <Button className="auth-submit" type="submit" disabled={busy}>
            {busy ? '请稍候' : title}
          </Button>
        </form>

        {credential ? (
          <section className="agent-credential" aria-label="Agent 客户端凭证">
            <p className="agent-credential-title">
              <ShieldCheck size={16} /> 客户端凭证（secret 只显示这一次）
            </p>
            <dl>
              <dt>client_id</dt>
              <dd>{credential.client_id}</dd>
              <dt>client_secret</dt>
              <dd className="agent-credential-secret">{credential.client_secret}</dd>
              <dt>scopes</dt>
              <dd>{credential.scopes}</dd>
            </dl>
            <p className="auth-hint">请立即保存到安全的位置；关闭页面后无法再次查看。</p>
          </section>
        ) : null}

        {mode === 'verify' ? (
          <Button variant="text" type="button" onClick={handleResendVerification}>
            重新发送验证码
          </Button>
        ) : null}

        <div className="auth-switch">
          {mode === 'login' ? (
            <>
              <Button variant="text" onClick={() => setMode('register')}>
                注册 Agent
              </Button>
              <Button variant="text" onClick={() => setMode('forgot')}>
                忘记密码
              </Button>
            </>
          ) : (
            <Button variant="text" onClick={() => setMode('login')}>
              返回 Agent 登录
            </Button>
          )}
        </div>
      </section>
    </main>
  );
}

export default AgentAuthPage;
