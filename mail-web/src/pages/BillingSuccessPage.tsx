import { CircleAlert, CircleCheck, CircleX, Clock, RefreshCw } from 'lucide-react';
import { useEffect, useState } from 'react';
import { isAuthFailureError } from '../api/client';
import type { MailOrder, MailOrderStatus } from '../api/mail';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { PageHead } from '../components/PageHead';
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

const STATUS_LABELS: Record<MailOrderStatus, string> = {
  pending: '处理中',
  paid: '已支付',
  granted: '已到账',
  failed: '已失败',
  expired: '已过期',
  refunded: '已退款',
};

function OrderStatusBadge({ status }: { status: MailOrderStatus }) {
  const tone =
    status === 'granted' || status === 'paid'
      ? 'badge--success'
      : status === 'failed' || status === 'expired' || status === 'refunded'
        ? 'badge--danger'
        : 'badge--warning';
  return <span className={`badge ${tone}`}>{STATUS_LABELS[status] ?? status}</span>;
}

function OrderSummary({ order }: { order: MailOrder }) {
  return (
    <dl className="order-summary" aria-label="订单信息">
      <div className="order-summary__row">
        <dt>订单号</dt>
        <dd className="mono">{order.id}</dd>
      </div>
      <div className="order-summary__row">
        <dt>购买数量</dt>
        <dd className="mono">{order.quantity} 个</dd>
      </div>
      <div className="order-summary__row">
        <dt>支付金额</dt>
        <dd className="mono">{formatOrderAmount(order)}</dd>
      </div>
      <div className="order-summary__row">
        <dt>支付渠道</dt>
        <dd>{order.provider}</dd>
      </div>
      <div className="order-summary__row">
        <dt>订单状态</dt>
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
          failure = new Error('订单数据为空');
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
                ? '订单已过期，请重新下单。'
                : '订单已退款，额外邮箱额度未发放。',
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
          message: describeGenericError(failure, '暂时无法查询订单，请稍后重试。'),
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
  }, [orderId, api, refreshSummary, retryKey]);

  const { phase, order, message } = result;

  return (
    <>
      <PageHead
        eyebrow="BILLING · RECEIPT"
        title="支付结果"
        description="支付完成后，订单与额度状态会自动同步到这里。"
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
              <h2>正在确认支付结果</h2>
              <p className="result-card__desc">
                正在获取订单 <span className="mono">{orderId}</span> 的最新状态，请稍候。
              </p>
            </>
          ) : null}

          {phase === 'pending' ? (
            <>
              <h2>正在确认支付结果</h2>
              <p className="result-card__desc">
                支付平台可能仍在处理，我们会自动刷新订单状态。请保持此页面打开。
              </p>
            </>
          ) : null}

          {phase === 'granted' ? (
            <>
              <h2>邮箱额度已到账</h2>
              <p className="result-card__desc">
                本次购买的额外邮箱额度已经计入你的 Agent，现在可以打开邮箱页领取新的地址。
              </p>
            </>
          ) : null}

          {phase === 'paid' ? (
            <>
              <h2>支付成功</h2>
              <p className="result-card__desc">
                支付已完成，额度正在到账。权益同步后可用额度会自动更新，你也可以稍后回到总览查看。
              </p>
            </>
          ) : null}

          {phase === 'failed' ? (
            <>
              <h2>支付失败</h2>
              <p className="result-card__desc">
                本次支付未完成，未产生权益变更。你可以返回账单重新发起购买。
              </p>
            </>
          ) : null}

          {phase === 'timeout' ? (
            <>
              <h2>仍在处理中</h2>
              <p className="result-card__desc">
                {message || '订单尚未确认完成。你可以继续查询，或稍后回到账单页查看。'}
              </p>
            </>
          ) : null}

          {phase === 'missing' ? (
            <>
              <h2>缺少订单号</h2>
              <p className="result-card__desc">
                请通过支付完成后的跳转链接访问此页面，或在账单页重新发起购买。
              </p>
            </>
          ) : null}

          {order ? <OrderSummary order={order} /> : null}

          <div className="result-card__actions">
            {phase === 'pending' ? (
              <Link to="/" className="btn btn--ghost">
                返回总览
              </Link>
            ) : null}
            {phase === 'granted' ? (
              <>
                <Link to="/" className="btn btn--primary">
                  查看总览
                </Link>
                <Link to="/billing" className="btn btn--secondary">
                  再买一些
                </Link>
              </>
            ) : null}
            {phase === 'paid' ? (
              <>
                <Link to="/" className="btn btn--primary">
                  查看总览
                </Link>
                <Link to="/billing" className="btn btn--secondary">
                  返回账单
                </Link>
              </>
            ) : null}
            {phase === 'failed' ? (
              <>
                <Link to="/billing" className="btn btn--primary">
                  重新购买
                </Link>
                <Link to="/" className="btn btn--secondary">
                  返回总览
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
                  继续查询
                </button>
                <Link to="/billing" className="btn btn--secondary">
                  返回账单
                </Link>
              </>
            ) : null}
            {phase === 'missing' ? (
              <Link to="/billing" className="btn btn--primary">
                前往购买
              </Link>
            ) : null}
          </div>

          {phase === 'pending' ? (
            <p className="result-card__hint">
              <span className="spinner" aria-hidden="true" />
              每 {ORDER_POLL_INTERVAL_MS / 1000} 秒自动查询一次，最多等待 90 秒
            </p>
          ) : null}
        </section>
        {orderId && !order ? (
          <p className="success-wrap__order mono">ORDER · {orderId}</p>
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
