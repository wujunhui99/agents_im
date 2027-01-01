import { CircleAlert, CircleCheck, Plus, Wallet } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { ApiError, isAuthFailureError } from '../api/client';
import type { MailAgent, MailApi, Mailbox, MailQuota } from '../api/mail';
import { useI18n } from '../i18n';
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
  const { t, locale } = useI18n();
  const [prefix, setPrefix] = useState('');
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [formErrorIsQuota, setFormErrorIsQuota] = useState(false);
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
          throw new Error(t('claim.error.domainsEmpty'));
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
        setDomainsError(describeGenericError(error, t('claim.error.domainsLoad'), locale));
      })
      .finally(() => {
        if (!cancelled) {
          setDomainsLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [api, agent.agent_id, domainsAttempt, locale, t]);

  const outOfQuota = quota !== null && quota.available_quantity <= 0;
  const totalQuota = quota ? quota.base_quantity + quota.purchased_quantity : null;

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (pending) {
      return;
    }
    if (domainsLoading || !domain) {
      setFormError(domainsError ?? t('claim.error.domainsLoading'));
      setFormErrorIsQuota(false);
      return;
    }
    const candidate = prefix.trim().toLowerCase();
    const validation = validateMailboxPrefix(candidate, locale);
    if (validation) {
      setFieldError(validation);
      setSuccess(null);
      return;
    }
    setFieldError(null);
    setFormError(null);
    setFormErrorIsQuota(false);
    setSuccess(null);
    setPending(true);
    try {
      const result = await api.claimMailbox(agent.agent_id, { prefix: candidate, domain });
      if (!result?.mailbox?.address) {
        throw new Error(t('claim.error.incomplete'));
      }
      onClaimed(result.mailbox, result.quota);
      setSuccess(t('claim.success', { address: result.mailbox.address }));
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
      const message = describeClaimError(error, locale);
      const code = error instanceof ApiError ? error.code.toUpperCase() : '';
      if (code === 'ALREADY_EXISTS') {
        setFieldError(message);
      } else {
        setFormError(message);
        setFormErrorIsQuota(code === 'QUOTA_EXCEEDED');
      }
    } finally {
      setPending(false);
    }
  };

  return (
    <form className="claim-card" onSubmit={(event) => void submit(event)} noValidate aria-labelledby="claim-title">
      <p className="eyebrow">CLAIM MAILBOX</p>
      <h2 id="claim-title">{t('claim.title')}</h2>
      <p className="claim-card__desc">{t('claim.desc1')}</p>
      <p className="claim-card__desc">{t('claim.desc2')}</p>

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
              {t('common.retry')}
            </button>
          </span>
        </div>
      ) : null}
      {formError ? (
        <div className="alert alert--error" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {formError}
            {formErrorIsQuota ? (
              <>
                {' '}
                <Link className="text-link text-link--inline" to="/billing">
                  {t('claim.billingLink')}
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
            {t('claim.quotaOutPrefix')}
            <Link className="text-link text-link--inline" to="/billing">
              {t('claim.quotaOutLink')}
            </Link>
            {t('claim.quotaOutSuffix')}
          </span>
        </div>
      ) : null}

      <div className={`field${fieldError ? ' field--invalid' : ''}`}>
        <label className="field__label" htmlFor="mailbox-prefix">
          {t('claim.field.prefix')}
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
            aria-label={t('claim.field.domainAria')}
          >
            {domains.length === 0 ? (
              <option value="">
                {domainsLoading ? t('claim.domain.loading') : t('claim.domain.unavailable')}
              </option>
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
            {t('claim.field.prefixHint')}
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
            {t('claim.submitting')}
          </>
        ) : (
          <>
            <Plus size={17} aria-hidden="true" />
            {t('claim.submit')}
          </>
        )}
      </button>

      <p className="claim-card__quota">
        {t('claim.quotaAvailable')}{' '}
        <strong className="mono" data-testid="claim-available">
          {quota ? quota.available_quantity : '—'}
        </strong>
        {t('claim.quotaUnit')}
        {totalQuota !== null ? (
          <span className="claim-card__quota-total">
            {t('claim.quotaTotal', { total: totalQuota })}
          </span>
        ) : null}
      </p>
    </form>
  );
}
