import { CircleAlert, CircleCheck, Plus, Wallet } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { ApiError, isAuthFailureError } from '../api/client';
import type { MailAgent, MailApi, Mailbox, MailQuota } from '../api/mail';
import { Link } from '../router';
import { describeClaimError, describeGenericError } from '../utils/errors';
import { validateMailboxPrefix } from '../utils/validation';

type ClaimMailboxFormProps = {
  agent: MailAgent;
  api: MailApi;
  quota: MailQuota | null;
  onClaimed: (mailbox: Mailbox, quota: MailQuota) => void;
  onRefresh: () => Promise<void>;
};

export function ClaimMailboxForm({
  agent,
  api,
  quota,
  onClaimed,
  onRefresh,
}: ClaimMailboxFormProps) {
  const [prefix, setPrefix] = useState('');
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [domains, setDomains] = useState<string[]>([]);
  const [domain, setDomain] = useState('');
  const [domainsLoading, setDomainsLoading] = useState(true);
  const [domainsError, setDomainsError] = useState<string | null>(null);
  const [domainsAttempt, setDomainsAttempt] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setDomainsLoading(true);
    setDomainsError(null);
    api
      .getDomains(agent.agent_id)
      .then((result) => {
        if (cancelled) {
          return;
        }
        const available = (result?.domains ?? []).filter(
          (item) => typeof item === 'string' && item.trim() !== '',
        );
        if (available.length === 0) {
          throw new Error('服务未返回可用的邮箱后缀，请稍后重试。');
        }
        setDomains(available);
        setDomain((previous) => {
          if (previous && available.includes(previous)) {
            return previous;
          }
          const preferred = result.default_domain?.trim();
          return preferred && available.includes(preferred) ? preferred : available[0];
        });
      })
      .catch((error: unknown) => {
        if (cancelled || isAuthFailureError(error)) {
          return;
        }
        setDomains([]);
        setDomainsError(describeGenericError(error, '无法加载可用的邮箱后缀，请稍后重试。'));
      })
      .finally(() => {
        if (!cancelled) {
          setDomainsLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [api, agent.agent_id, domainsAttempt]);

  const outOfQuota = quota !== null && quota.available_quantity <= 0;
  const totalQuota = quota ? quota.base_quantity + quota.purchased_quantity : null;

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (pending) {
      return;
    }
    if (domainsLoading || !domain) {
      setFormError(domainsError ?? '邮箱后缀还在加载中，请稍后再试。');
      return;
    }
    const candidate = prefix.trim().toLowerCase();
    const validation = validateMailboxPrefix(candidate);
    if (validation) {
      setFieldError(validation);
      setSuccess(null);
      return;
    }
    setFieldError(null);
    setFormError(null);
    setSuccess(null);
    setPending(true);
    try {
      const result = await api.claimMailbox(agent.agent_id, { prefix: candidate, domain });
      if (!result?.mailbox?.address) {
        throw new Error('服务返回的邮箱信息不完整，请刷新后查看列表。');
      }
      onClaimed(result.mailbox, result.quota);
      setSuccess(`已领取 ${result.mailbox.address}，现在可以打开收件箱查看邮件。`);
      setPrefix('');
      // Spec: refresh the list and quota after a successful claim.
      try {
        await onRefresh();
      } catch {
        // Refresh errors surface through the page-level banner; the claim itself succeeded.
      }
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      const message = describeClaimError(error);
      if (error instanceof ApiError && error.code.toUpperCase() === 'ALREADY_EXISTS') {
        setFieldError(message);
      } else {
        setFormError(message);
      }
    } finally {
      setPending(false);
    }
  };

  return (
    <form className="claim-card" onSubmit={(event) => void submit(event)} noValidate aria-labelledby="claim-title">
      <p className="eyebrow">CLAIM MAILBOX</p>
    <h2 id="claim-title">领取新邮箱</h2>
    <p className="claim-card__desc">
      输入前缀并选择邮箱后缀。新地址会立即出现在邮箱列表中。
    </p>
    <p className="claim-card__desc">
      免费额度按账号共享：每个免费账号最多 3 个免费邮箱，每个 Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个；@agtim.io 及超额邮箱需要购买额度。
    </p>

    {domainsError ? (
      <div className="alert alert--error" role="alert">
        <CircleAlert size={16} aria-hidden="true" />
        <span>
          {domainsError}{' '}
          <button
            type="button"
            className="text-link text-link--inline"
            onClick={() => setDomainsAttempt((attempt) => attempt + 1)}
          >
            重试
          </button>
        </span>
      </div>
    ) : null}
    {formError ? (
        <div className="alert alert--error" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {formError}
            {formError.includes('额度不足') ? (
              <>
                {' '}
                <Link className="text-link text-link--inline" to="/billing">
                  前往 Billing
                </Link>
              </>
            ) : null}
          </span>
        </div>
      ) : null}
      {success ? (
        <div className="alert alert--success" role="status">
          <CircleCheck size={16} aria-hidden="true" />
          <span>{success}</span>
        </div>
      ) : null}
      {outOfQuota ? (
        <div className="alert alert--warning">
          <Wallet size={16} aria-hidden="true" />
          <span>
            当前可用额度为 0。仍可提交，若额度不足服务端会给出提示；也可以先
            <Link className="text-link text-link--inline" to="/billing">
              购买更多额度
            </Link>
            。
          </span>
        </div>
      ) : null}

      <div className={`field${fieldError ? ' field--invalid' : ''}`}>
        <label className="field__label" htmlFor="mailbox-prefix">
          邮箱前缀
        </label>
        <div className={`claim-input-group${fieldError ? ' claim-input-group--invalid' : ''}`}>
          <input
            id="mailbox-prefix"
            name="mailbox-prefix"
            className="claim-input-group__input mono"
            type="text"
            value={prefix}
            onChange={(event) => {
              setPrefix(event.target.value.toLowerCase());
              if (fieldError) {
                setFieldError(null);
              }
            }}
            placeholder="research"
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? 'mailbox-prefix-error' : 'mailbox-prefix-hint'}
          />
      <select
        id="mailbox-domain"
        name="mailbox-domain"
        className="claim-input-group__domain mono"
        value={domain}
        onChange={(event) => {
          setDomain(event.target.value);
          if (fieldError) {
            setFieldError(null);
          }
        }}
        disabled={domainsLoading || domains.length === 0}
        aria-label="邮箱后缀"
      >
        {domains.length === 0 ? (
          <option value="">{domainsLoading ? '加载中…' : '不可用'}</option>
        ) : (
          domains.map((item) => (
            <option key={item} value={item}>
              @{item}
            </option>
          ))
        )}
      </select>
        </div>
        {fieldError ? (
          <p className="field__error" id="mailbox-prefix-error" role="alert">
            {fieldError}
          </p>
        ) : (
          <p className="field__hint" id="mailbox-prefix-hint">
            3–32 位，只能使用小写字母、数字、点（.）、下划线（_）和连字符（-）；首尾须为字母或数字，不能包含连续的点。
          </p>
        )}
      </div>

    <button
      type="submit"
      className="btn btn--primary btn--lg btn--block"
      disabled={pending || domainsLoading || !domain}
    >
        {pending ? (
          <>
            <span className="spinner" aria-hidden="true" />
            正在领取…
          </>
        ) : (
          <>
            <Plus size={17} aria-hidden="true" />
            领取邮箱
          </>
        )}
      </button>

      <p className="claim-card__quota">
        可用额度{' '}
        <strong className="mono" data-testid="claim-available">
          {quota ? quota.available_quantity : '—'}
        </strong>{' '}
        个
        {totalQuota !== null ? (
          <span className="claim-card__quota-total">共 {totalQuota} 个</span>
        ) : null}
      </p>
    </form>
  );
}
