import {
  ArrowRight,
  CircleAlert,
  CircleCheck,
  CircleDollarSign,
  Info,
  Minus,
  Plus,
  ReceiptText,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  User,
  Wallet,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { isAuthFailureError } from '../api/client';
import type { MailPlans } from '../api/mail';
import { useAuth } from '../auth/AuthContext';
import { useI18n } from '../i18n';
import { useMailData } from '../auth/MailDataContext';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { parseUsdToCents } from '../utils/format';
import {
  calculateTotalCents,
  formatUsdCents,
  resolveMinQuantity,
  validatePurchaseQuantity,
} from '../utils/billing';
import { describeGenericError, describeOrderError } from '../utils/errors';
import { redirectTo } from '../utils/redirect';

export function BillingPage() {
  const { api, session } = useAuth();
  const { quota, loading, refreshing, error, refresh } = useMailData();
  const { t, locale } = useI18n();
  const accountName = session?.user.displayName || session?.user.email || '';
  const accountEmail = session?.user.email || '';
  const [plans, setPlans] = useState<MailPlans | null>(null);
  const [plansLoading, setPlansLoading] = useState(true);
  const [plansError, setPlansError] = useState<string | null>(null);
  const [plansReloadKey, setPlansReloadKey] = useState(0);
  const [quantityInput, setQuantityInput] = useState('');
  const [provider, setProvider] = useState<string | null>(null);
  const [orderPending, setOrderPending] = useState(false);
  const [orderError, setOrderError] = useState<string | null>(null);

  // orderPending only covers creating the order and obtaining checkout_url.
  // A page restored from the back-forward cache (Back from the provider
  // checkout) keeps its React state, so release the flag when it is shown.
  useEffect(() => {
    const handlePageShow = (event: PageTransitionEvent) => {
      if (event.persisted) {
        setOrderPending(false);
      }
    };
    window.addEventListener('pageshow', handlePageShow);
    return () => window.removeEventListener('pageshow', handlePageShow);
  }, []);

  useEffect(() => {
    let cancelled = false;
    setPlansLoading(true);
    setPlansError(null);
    api.mail
      .getPlans()
      .then((data) => {
        if (cancelled) {
          return;
        }
        setPlans(data);
        setQuantityInput(String(resolveMinQuantity(data)));
        const providerList = data.providers ?? [];
        const preferred =
          providerList.find((item) => item.id === data.default_provider && item.available) ??
          providerList.find((item) => item.available) ??
          null;
        setProvider(preferred?.id ?? null);
        setPlansLoading(false);
      })
      .catch((cause: unknown) => {
        if (cancelled || isAuthFailureError(cause)) {
          return;
        }
        setPlansError(describeGenericError(cause, t('billing.error.plansLoad'), locale));
        setPlansLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [api, locale, plansReloadKey, t]);

  if (loading) {
    return <BillingSkeleton />;
  }
  if (error && !quota) {
    return (
      <>
        <PageHead
          eyebrow="BILLING"
          title={t('billing.title')}
          description={t('billing.description')}
        />
        <PageError
          message={describeGenericError(error, t('billing.error.load'), locale)}
          onRetry={() => {
            void refresh();
          }}
          retrying={refreshing}
        />
      </>
    );
  }
  if (plansError) {
    return (
      <>
        <PageHead
          eyebrow="BILLING"
          title={t('billing.title')}
          description={t('billing.description')}
        />
        <PageError
          title={t('billing.plans.title')}
          message={plansError}
          onRetry={() => setPlansReloadKey((value) => value + 1)}
        />
      </>
    );
  }
  if (plansLoading || !plans) {
    return <BillingSkeleton />;
  }

  const currency = plans.currency || 'USD';
  const minQuantity = resolveMinQuantity(plans);
  const quantityValidation = validatePurchaseQuantity(quantityInput, minQuantity, locale);
  const unitCents = parseUsdToCents(plans.unit_price_usd);
  const totalCents =
    quantityValidation.ok && unitCents !== null
      ? calculateTotalCents(plans.unit_price_usd, quantityValidation.quantity)
      : null;
  const minTotalCents = calculateTotalCents(plans.unit_price_usd, minQuantity);
  const providers = plans.providers ?? [];
  const selectedProvider =
    providers.find((item) => item.id === provider && item.available) ?? null;
  const termLabel = plans.term_months
    ? t('billing.term.months', { months: plans.term_months })
    : t('billing.term.annual');
  const minusDisabled =
    quantityValidation.ok && quantityValidation.quantity <= minQuantity;
  const continueDisabled =
    orderPending ||
    !quantityValidation.ok ||
    totalCents === null ||
    !selectedProvider ||
    providers.length === 0;

  const stepQuantity = (delta: number) => {
    setOrderError(null);
    if (!quantityValidation.ok) {
      setQuantityInput(String(minQuantity));
      return;
    }
    const next = Math.max(minQuantity, quantityValidation.quantity + delta);
    setQuantityInput(String(next));
  };

  const continueToPayment = async () => {
    if (orderPending) {
      return;
    }
    if (!quantityValidation.ok) {
      setOrderError(quantityValidation.message);
      return;
    }
    if (!selectedProvider) {
      setOrderError(t('billing.error.noProvider'));
      return;
    }
    if (totalCents === null) {
      setOrderError(t('billing.error.noTotal'));
      return;
    }
    setOrderError(null);
    setOrderPending(true);
    try {
      // Only quantity + provider go to the server. Amount, buyer and owner are
      // derived server-side from the catalog and the logged-in human account.
      const result = await api.mail.createOrder({
        quantity: quantityValidation.quantity,
        provider: selectedProvider.id,
      });
      if (!result?.order?.checkout_url) {
        setOrderError(t('billing.error.missingCheckout'));
        setOrderPending(false);
        return;
      }
      // The checkout URL is in hand: the pending label must not survive the
      // redirect or a bfcache restore of this page.
      setOrderPending(false);
      redirectTo(result.order.checkout_url);
    } catch (cause) {
      setOrderPending(false);
      if (isAuthFailureError(cause)) {
        return;
      }
      setOrderError(describeOrderError(cause, locale));
    }
  };

  return (
    <>
      <PageHead
        eyebrow="BILLING"
        title={t('billing.title')}
        description={t('billing.description')}
      />

      {error ? (
        <div className="alert alert--error page-alert" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {t('billing.error.refresh', { message: describeGenericError(error, undefined, locale) })}
          </span>
          <button
            type="button"
            className="text-link text-link--inline"
            onClick={() => {
              void refresh();
            }}
          >
            {t('common.retry')}
          </button>
        </div>
      ) : null}

      <div className="billing-grid">
        <section className="card billing-config" aria-labelledby="billing-config-title">
          <div className="billing-config__head">
            <div>
              <p className="eyebrow">EXTRA MAILBOXES</p>
              <h2 id="billing-config-title">{t('billing.config.title')}</h2>
            </div>
            <span className="badge badge--gold">{t('billing.config.badge')}</span>
          </div>

          <div className="billing-agent">
            <span className="billing-agent__icon" aria-hidden="true">
              <User size={16} />
            </span>
            <span className="billing-agent__text">
              <span className="billing-agent__label">{t('billing.account.label')}</span>
              <span className="billing-agent__value">
                {accountName}{' '}
                <span className="mono">{accountEmail}</span>
              </span>
            </span>
            <span className="billing-agent__quota mono">
              {quota ? t('billing.account.purchased', { count: quota.purchased_quantity }) : ''}
            </span>
          </div>

          <div className={`field${quantityValidation.ok ? '' : ' field--invalid'}`}>
            <label className="field__label" htmlFor="billing-quantity">
              {t('billing.quantity.label')}
            </label>
            <div className="qty-control">
              <button
                type="button"
                className="qty-control__btn"
                onClick={() => stepQuantity(-1)}
                aria-label={t('billing.quantity.decrease')}
                disabled={minusDisabled}
              >
                <Minus size={16} aria-hidden="true" />
              </button>
              <input
                id="billing-quantity"
                className="qty-control__input mono"
                type="text"
                inputMode="numeric"
                autoComplete="off"
                value={quantityInput}
                onChange={(event) => {
                  setQuantityInput(event.target.value);
                  setOrderError(null);
                }}
                aria-invalid={quantityValidation.ok ? undefined : true}
                aria-describedby={
                  quantityValidation.ok ? 'billing-quantity-hint' : 'billing-quantity-error'
                }
              />
              <button
                type="button"
                className="qty-control__btn"
                onClick={() => stepQuantity(1)}
                aria-label={t('billing.quantity.increase')}
              >
                <Plus size={16} aria-hidden="true" />
              </button>
            </div>
            {quantityValidation.ok ? (
              <p className="field__hint" id="billing-quantity-hint">
                {t('billing.quantity.hint', {
                  min: minQuantity,
                  min1: minQuantity + 1,
                  min2: minQuantity + 2,
                })}
              </p>
            ) : (
              <p className="field__error" id="billing-quantity-error" role="alert">
                {quantityValidation.message}
              </p>
            )}
          </div>

          <fieldset className="providers">
            <legend className="field__label">{t('billing.provider.legend')}</legend>
            {providers.length === 0 ? (
              <p className="field__hint">{t('billing.provider.none')}</p>
            ) : (
              <div className="provider-grid">
                {providers.map((item) => {
                  const selected = provider === item.id;
                  return (
                    <label
                      key={item.id}
                      className={`provider-card${selected ? ' provider-card--selected' : ''}${item.available ? '' : ' provider-card--disabled'}`}
                    >
                      <input
                        type="radio"
                        name="provider"
                        value={item.id}
                        checked={selected}
                        disabled={!item.available}
                        onChange={() => {
                          setProvider(item.id);
                          setOrderError(null);
                        }}
                      />
                      <span className="provider-card__radio" aria-hidden="true" />
                      <span className="provider-card__text">
                        <span className="provider-card__label">{item.label || item.id}</span>
                        <span className="provider-card__id mono">{item.id}</span>
                      </span>
                      {!item.available ? (
                        <span className="badge badge--muted">{t('billing.provider.unavailable')}</span>
                      ) : selected ? (
                        <span className="provider-card__check" aria-hidden="true">
                          <CircleCheck size={16} />
                        </span>
                      ) : null}
                    </label>
                  );
                })}
              </div>
            )}
          </fieldset>

          <div className="order-total">
            <div className="order-total__left">
              <span className="order-total__label">{t('billing.total.label')}</span>
              <span className="order-total__math mono">
                {quantityValidation.ok && unitCents !== null
                  ? t('billing.total.math', {
                      price: formatUsdCents(unitCents, currency),
                      quantity: quantityValidation.quantity,
                    })
                  : t('billing.total.waiting')}
              </span>
            </div>
            <div className="order-total__right">
              <strong data-testid="order-total">
                {totalCents !== null ? formatUsdCents(totalCents, currency) : '—'}
              </strong>
              <span className="mono">{currency}</span>
            </div>
          </div>

          {orderError ? (
            <div className="alert alert--error" role="alert">
              <CircleAlert size={16} aria-hidden="true" />
              <span>{orderError}</span>
            </div>
          ) : null}

          <button
            type="button"
            className="btn btn--primary btn--lg btn--block"
            onClick={() => void continueToPayment()}
            disabled={continueDisabled}
          >
            {orderPending ? (
              <>
                <span className="spinner" aria-hidden="true" />
                {t('billing.order.pending')}
              </>
            ) : (
              <>
                {t('billing.order.submit')}
                <ArrowRight size={16} aria-hidden="true" />
              </>
            )}
          </button>
          <p className="billing-config__foot">
            <ShieldCheck size={14} aria-hidden="true" />
            <span>{t('billing.config.foot')}</span>
          </p>
        </section>

        <aside className="card billing-facts" aria-labelledby="billing-facts-title">
          <p className="eyebrow">HOW IT WORKS</p>
          <h2 id="billing-facts-title">{t('billing.facts.title')}</h2>
          <ul className="fact-list">
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <Sparkles size={16} />
              </span>
              <div>
                <strong>{t('billing.facts.freeTitle')}</strong>
                <p>{t('billing.facts.freeCopy')}</p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <CircleDollarSign size={16} />
              </span>
              <div>
                <strong>
                  {t('billing.facts.extraTitle', {
                    price:
                      unitCents !== null
                        ? t('billing.price.perUnit', {
                            price: formatUsdCents(unitCents, currency),
                          })
                        : t('billing.price.pending'),
                    term: termLabel,
                  })}
                </strong>
                <p>{t('billing.facts.cycle', { term: termLabel })}</p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <Wallet size={16} />
              </span>
              <div>
                <strong>{t('billing.facts.minTitle', { min: minQuantity })}</strong>
                <p>
                  {t('billing.facts.minCopy', {
                    min: minQuantity,
                    total: minTotalCents !== null ? formatUsdCents(minTotalCents, currency) : '—',
                  })}
                </p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <ReceiptText size={16} />
              </span>
              <div>
                <strong>{t('billing.facts.oneTimeTitle')}</strong>
                <p>{t('billing.facts.oneTimeCopy')}</p>
              </div>
            </li>
          </ul>
          <div className="billing-facts__note">
            <Info size={14} aria-hidden="true" />
            <span>{t('billing.facts.note')}</span>
          </div>
          <button
            type="button"
            className="btn btn--ghost btn--sm billing-facts__refresh"
            onClick={() => setPlansReloadKey((value) => value + 1)}
          >
            <RefreshCw size={14} aria-hidden="true" />
            {t('billing.facts.refresh')}
          </button>
        </aside>
      </div>
    </>
  );
}

function BillingSkeleton() {
  const { t } = useI18n();
  return (
    <div className="page-skeleton" role="status" aria-label={t('billing.loadingAria')}>
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="billing-grid">
        <span className="skeleton skeleton--card skeleton--tall" />
        <span className="skeleton skeleton--card skeleton--tall" />
      </div>
      <span className="sr-only">{t('common.loading')}</span>
    </div>
  );
}
