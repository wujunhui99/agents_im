import { CircleAlert, CircleCheck, CircleX, Clock, RefreshCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { isAuthFailureError } from '../api/client';
import type { MailOrder, MailOrderStatus } from '../api/mail';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { PageHead } from '../components/PageHead';
import { useI18n, type TranslationKey } from '../i18n';
import { Link, useLocation } from '../router';
import { describeGenericError } from '../utils/errors';
import { formatOrderAmount } from '../utils/format';

export const ORDER_POLL_INTERVAL_MS = 1500;
export const ORDER_POLL_TIMEOUT_MS = 90_000;

type ResultPhase = 'loading' | 'pending' | 'paid' | 'granted' | 'failed' | 'timeout' | 'missing';

type ResultState = {
  phase: ResultPhase;
  order: MailOrder | null;
  message: string | null;
};

const STATUS_KEYS: Record<MailOrderStatus, TranslationKey> = {
  pending: 'billingSuccess.status.pending',
  paid: 'billingSuccess.status.paid',
  granted: 'billingSuccess.status.granted',
  failed: 'billingSuccess.status.failed',
  expired: 'billingSuccess.status.expired',
  refunded: 'billingSuccess.status.refunded',
};

function OrderStatusBadge({ status }: { status: MailOrderStatus }) {
  const { t } = useI18n();
  const tone =
    status === 'granted' || status === 'paid'
      ? 'badge--success'
      : status === 'failed' || status === 'expired' || status === 'refunded'
        ? 'badge--danger'
        : 'badge--warning';
  const labelKey = STATUS_KEYS[status];
  return <span className={`badge ${tone}`}>{labelKey ? t(labelKey) : status}</span>;
}

function OrderSummary({ order }: { order: MailOrder }) {
  const { t } = useI18n();
  return (
    <dl className="order-summary" aria-label={t('billingSuccess.order.aria')}>
      <div className="order-summary__row">
        <dt>{t('billingSuccess.order.id')}</dt>
        <dd className="mono">{order.id}</dd>
      </div>
      <div className="order-summary__row">
        <dt>{t('billingSuccess.order.quantity')}</dt>
        <dd className="mono">
          {t('billingSuccess.order.quantityValue', { quantity: order.quantity })}
        </dd>
      </div>
      <div className="order-summary__row">
        <dt>{t('billingSuccess.order.amount')}</dt>
        <dd className="mono">{formatOrderAmount(order)}</dd>
      </div>
      <div className="order-summary__row">
        <dt>{t('billingSuccess.order.provider')}</dt>
        <dd>{order.provider}</dd>
      </div>
      <div className="order-summary__row">
        <dt>{t('billingSuccess.order.status')}</dt>
        <dd>
          <OrderStatusBadge status={order.status} />
        </dd>
      </div>
    </dl>
  );
}

export function BillingSuccessPage() {
  const { search } = useLocation();
  const { api } = useAuth();
  const { refreshSummary } = useMailData();
  const { t, locale } = useI18n();
  const orderId = (new URLSearchParams(search).get('order') ?? '').trim();
  const [retryKey, setRetryKey] = useState(0);
  const [result, setResult] = useState<ResultState>({
    phase: orderId ? 'loading' : 'missing',
    order: null,
    message: null,
  });

  useEffect(() => {
    if (!orderId) {
      setResult({ phase: 'missing', order: null, message: null });
      return;
    }
    let disposed = false;
    let timer: number | undefined;
    const deadline = Date.now() + ORDER_POLL_TIMEOUT_MS;
    setResult({ phase: 'loading', order: null, message: null });

    const tick = async () => {
      let order: MailOrder | null = null;
      let failure: unknown = null;
      try {
        const data = await api.mail.getOrder(orderId);
        order = data.order ?? null;
        if (!order) {
          failure = new Error(t('billingSuccess.error.emptyOrder'));
        }
      } catch (error) {
        failure = error;
      }
      if (disposed) {
        return;
      }
      if (order) {
        if (order.status === 'expired' || order.status === 'refunded') {
          setResult({
            phase: 'failed',
            order,
            message:
              order.status === 'expired'
                ? t('billingSuccess.message.expired')
                : t('billingSuccess.message.refunded'),
          });
          return;
        }
        if (order.status === 'granted' || order.status === 'paid' || order.status === 'failed') {
          setResult({ phase: order.status, order, message: null });
          if (order.status === 'granted' || order.status === 'paid') {
            void refreshSummary();
          }
          return;
        }
        if (Date.now() >= deadline) {
          setResult({ phase: 'timeout', order, message: null });
          return;
        }
        setResult({ phase: 'pending', order, message: null });
        timer = window.setTimeout(() => {
          void tick();
        }, ORDER_POLL_INTERVAL_MS);
        return;
      }
      if (failure && isAuthFailureError(failure)) {
        return;
      }
      if (Date.now() >= deadline) {
        setResult({
          phase: 'timeout',
          order: null,
          message: describeGenericError(failure, t('billingSuccess.error.timeout'), locale),
        });
        return;
      }
      setResult((previous) => ({ phase: 'pending', order: previous.order, message: null }));
      timer = window.setTimeout(() => {
        void tick();
      }, ORDER_POLL_INTERVAL_MS);
    };

    void tick();
    return () => {
      disposed = true;
      if (timer !== undefined) {
        window.clearTimeout(timer);
      }
    };
  }, [orderId, api, refreshSummary, retryKey, locale, t]);

  const { phase, order, message } = result;

  return (
    <>
      <PageHead
        eyebrow="BILLING · RECEIPT"
        title={t('billingSuccess.title')}
        description={t('billingSuccess.description')}
      />

      <div className="success-wrap">
        <section
          className={`card result-card result-card--${phase}`}
          aria-live="polite"
          aria-busy={phase === 'loading'}
        >
          <ResultIcon phase={phase} />

          {phase === 'loading' ? (
            <>
              <h2>{t('billingSuccess.heading.loading')}</h2>
              <p className="result-card__desc">
                {t('billingSuccess.loading.desc', { orderId })}
              </p>
            </>
          ) : null}

          {phase === 'pending' ? (
            <>
              <h2>{t('billingSuccess.heading.loading')}</h2>
              <p className="result-card__desc">{t('billingSuccess.pending.desc')}</p>
            </>
          ) : null}

          {phase === 'granted' ? (
            <>
              <h2>{t('billingSuccess.granted.heading')}</h2>
              <p className="result-card__desc">{t('billingSuccess.granted.desc')}</p>
            </>
          ) : null}

          {phase === 'paid' ? (
            <>
              <h2>{t('billingSuccess.paid.heading')}</h2>
              <p className="result-card__desc">{t('billingSuccess.paid.desc')}</p>
            </>
          ) : null}

          {phase === 'failed' ? (
            <>
              <h2>{t('billingSuccess.failed.heading')}</h2>
              <p className="result-card__desc">{t('billingSuccess.failed.desc')}</p>
            </>
          ) : null}

          {phase === 'timeout' ? (
            <>
              <h2>{t('billingSuccess.timeout.heading')}</h2>
              <p className="result-card__desc">{message || t('billingSuccess.timeout.desc')}</p>
            </>
          ) : null}

          {phase === 'missing' ? (
            <>
              <h2>{t('billingSuccess.missing.heading')}</h2>
              <p className="result-card__desc">{t('billingSuccess.missing.desc')}</p>
            </>
          ) : null}

          {order ? <OrderSummary order={order} /> : null}

          <div className="result-card__actions">
            {phase === 'pending' ? (
              <Link to="/" className="btn btn--ghost">
                {t('billingSuccess.action.backOverview')}
              </Link>
            ) : null}
            {phase === 'granted' ? (
              <>
                <Link to="/" className="btn btn--primary">
                  {t('billingSuccess.action.viewOverview')}
                </Link>
                <Link to="/billing" className="btn btn--secondary">
                  {t('billingSuccess.action.buyMore')}
                </Link>
              </>
            ) : null}
            {phase === 'paid' ? (
              <>
                <Link to="/" className="btn btn--primary">
                  {t('billingSuccess.action.viewOverview')}
                </Link>
                <Link to="/billing" className="btn btn--secondary">
                  {t('billingSuccess.action.backBilling')}
                </Link>
              </>
            ) : null}
            {phase === 'failed' ? (
              <>
                <Link to="/billing" className="btn btn--primary">
                  {t('billingSuccess.action.buyAgain')}
                </Link>
                <Link to="/" className="btn btn--secondary">
                  {t('billingSuccess.action.backOverview')}
                </Link>
              </>
            ) : null}
            {phase === 'timeout' ? (
              <>
                <button
                  type="button"
                  className="btn btn--primary"
                  onClick={() => setRetryKey((value) => value + 1)}
                >
                  <RefreshCw size={15} aria-hidden="true" />
                  {t('billingSuccess.action.checkAgain')}
                </button>
                <Link to="/billing" className="btn btn--secondary">
                  {t('billingSuccess.action.backBilling')}
                </Link>
              </>
            ) : null}
            {phase === 'missing' ? (
              <Link to="/billing" className="btn btn--primary">
                {t('billingSuccess.action.goBuy')}
              </Link>
            ) : null}
          </div>

          {phase === 'pending' ? (
            <p className="result-card__hint">
              <span className="spinner" aria-hidden="true" />
              {t('billingSuccess.pollHint', {
                seconds: ORDER_POLL_INTERVAL_MS / 1000,
                timeout: ORDER_POLL_TIMEOUT_MS / 1000,
              })}
            </p>
          ) : null}
        </section>
        {orderId && !order ? (
          <p className="success-wrap__order mono">
            {t('billingSuccess.order.label', { id: orderId })}
          </p>
        ) : null}
      </div>
    </>
  );
}

function ResultIcon({ phase }: { phase: ResultPhase }) {
  if (phase === 'loading') {
    return (
      <span className="result-card__icon result-card__icon--neutral" aria-hidden="true">
        <span className="spinner spinner--lg" />
      </span>
    );
  }
  if (phase === 'granted' || phase === 'paid') {
    return (
      <span className="result-card__icon result-card__icon--success" aria-hidden="true">
        <CircleCheck size={30} />
      </span>
    );
  }
  if (phase === 'failed') {
    return (
      <span className="result-card__icon result-card__icon--danger" aria-hidden="true">
        <CircleX size={30} />
      </span>
    );
  }
  if (phase === 'missing') {
    return (
      <span className="result-card__icon result-card__icon--danger" aria-hidden="true">
        <CircleAlert size={30} />
      </span>
    );
  }
  return (
    <span
      className={`result-card__icon ${phase === 'timeout' ? 'result-card__icon--warning' : 'result-card__icon--warning'}`}
      aria-hidden="true"
    >
      <Clock size={30} />
    </span>
  );
}
