import {
  ArrowRight,
  Bot,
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
  Wallet,
} from 'lucide-react';
import { useEffect, useState } from 'react';
import { isAuthFailureError } from '../api/client';
import type { MailPlans } from '../api/mail';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { EmptyAgentState } from '../components/EmptyAgentState';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { parseUsdToCents, shortId } from '../utils/format';
import {
  calculateTotalCents,
  formatUsdCents,
  resolveMinQuantity,
  validatePurchaseQuantity,
} from '../utils/billing';
import { describeGenericError, describeOrderError } from '../utils/errors';
import { redirectTo } from '../utils/redirect';

export function BillingPage() {
  const { api } = useAuth();
  const { agent, quota, loading, refreshing, error, refresh } = useMailData();
  const [plans, setPlans] = useState<MailPlans | null>(null);
  const [plansLoading, setPlansLoading] = useState(true);
  const [plansError, setPlansError] = useState<string | null>(null);
  const [plansReloadKey, setPlansReloadKey] = useState(0);
  const [quantityInput, setQuantityInput] = useState('');
  const [provider, setProvider] = useState<string | null>(null);
  const [orderPending, setOrderPending] = useState(false);
  const [orderError, setOrderError] = useState<string | null>(null);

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
        setPlansError(describeGenericError(cause, '无法加载价格方案，请稍后重试。'));
        setPlansLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [api, plansReloadKey]);

  if (loading) {
    return <BillingSkeleton />;
  }
  if (error && !agent) {
    return (
      <>
        <PageHead
          eyebrow="BILLING"
          title="账单"
          description="为当前 Agent 购买额外的邮箱额度。按年一次性付费，无自动续费。"
        />
        <PageError
          message={describeGenericError(error, '无法加载 Agent 与额度信息，请稍后重试。')}
          onRetry={() => {
            void refresh();
          }}
          retrying={refreshing}
        />
      </>
    );
  }
  if (!agent) {
    return (
      <>
        <PageHead
          eyebrow="BILLING"
          title="账单"
          description="为当前 Agent 购买额外的邮箱额度。按年一次性付费，无自动续费。"
        />
        <EmptyAgentState
          onRefresh={() => {
            void refresh();
          }}
          refreshing={refreshing}
        />
      </>
    );
  }
  if (plansError) {
    return (
      <>
        <PageHead
          eyebrow="BILLING"
          title="账单"
          description="为当前 Agent 购买额外的邮箱额度。按年一次性付费，无自动续费。"
        />
        <PageError
          title="无法加载价格方案"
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
  const quantityValidation = validatePurchaseQuantity(quantityInput, minQuantity);
  const unitCents = parseUsdToCents(plans.unit_price_usd);
  const totalCents =
    quantityValidation.ok && unitCents !== null
      ? calculateTotalCents(plans.unit_price_usd, quantityValidation.quantity)
      : null;
  const minTotalCents = calculateTotalCents(plans.unit_price_usd, minQuantity);
  const providers = plans.providers ?? [];
  const selectedProvider =
    providers.find((item) => item.id === provider && item.available) ?? null;
  const termLabel = plans.term_months ? `${plans.term_months} 个月` : '按年';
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
      setOrderError('当前没有可用的支付渠道，请稍后重试。');
      return;
    }
    if (totalCents === null) {
      setOrderError('无法计算订单金额，请检查购买数量后重试。');
      return;
    }
    setOrderError(null);
    setOrderPending(true);
    try {
      // Only quantity + provider go to the server. Amount, buyer and agent are
      // derived server-side from the catalog and the logged-in account.
      const result = await api.mail.createOrder(agent.agent_id, {
        quantity: quantityValidation.quantity,
        provider: selectedProvider.id,
      });
      if (!result?.order?.checkout_url) {
        setOrderError('订单已创建，但缺少支付链接。请稍后重试或联系支持。');
        setOrderPending(false);
        return;
      }
      redirectTo(result.order.checkout_url);
    } catch (cause) {
      if (isAuthFailureError(cause)) {
        return;
      }
      setOrderError(describeOrderError(cause));
      setOrderPending(false);
    }
  };

  return (
    <>
      <PageHead
        eyebrow="BILLING"
        title="账单"
        description="为当前 Agent 购买额外的邮箱额度。按年一次性付费，无自动续费。"
      />

      {error ? (
        <div className="alert alert--error page-alert" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>刷新额度时遇到问题：{describeGenericError(error)}</span>
          <button
            type="button"
            className="text-link text-link--inline"
            onClick={() => {
              void refresh();
            }}
          >
            重试
          </button>
        </div>
      ) : null}

      <div className="billing-grid">
        <section className="card billing-config" aria-labelledby="billing-config-title">
          <div className="billing-config__head">
            <div>
              <p className="eyebrow">EXTRA MAILBOXES</p>
              <h2 id="billing-config-title">购买额外邮箱额度</h2>
            </div>
            <span className="badge badge--gold">一次性年付</span>
          </div>

          <div className="billing-agent">
            <span className="billing-agent__icon" aria-hidden="true">
              <Bot size={16} />
            </span>
            <span className="billing-agent__text">
              <span className="billing-agent__label">额度将归属当前 Agent</span>
              <span className="billing-agent__value">
                {agent.display_name || agent.email}{' '}
                <span className="mono">{shortId(agent.agent_id)}</span>
              </span>
            </span>
            <span className="billing-agent__quota mono">
              {quota ? `已购买 ${quota.purchased_quantity}` : ''}
            </span>
          </div>

          <div className={`field${quantityValidation.ok ? '' : ' field--invalid'}`}>
            <label className="field__label" htmlFor="billing-quantity">
              购买数量
            </label>
            <div className="qty-control">
              <button
                type="button"
                className="qty-control__btn"
                onClick={() => stepQuantity(-1)}
                aria-label="减少数量"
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
                aria-label="增加数量"
              >
                <Plus size={16} aria-hidden="true" />
              </button>
            </div>
            {quantityValidation.ok ? (
              <p className="field__hint" id="billing-quantity-hint">
                最少 {minQuantity} 个，可按整数增加（{minQuantity}、{minQuantity + 1}、
                {minQuantity + 2}…）。
              </p>
            ) : (
              <p className="field__error" id="billing-quantity-error" role="alert">
                {quantityValidation.message}
              </p>
            )}
          </div>

          <fieldset className="providers">
            <legend className="field__label">支付渠道</legend>
            {providers.length === 0 ? (
              <p className="field__hint">当前没有可用的支付渠道，请稍后重试或联系我们。</p>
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
                        <span className="badge badge--muted">Unavailable</span>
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
              <span className="order-total__label">本次应付</span>
              <span className="order-total__math mono">
                {quantityValidation.ok && unitCents !== null
                  ? `${formatUsdCents(unitCents, currency)} × ${quantityValidation.quantity} 个`
                  : '等待有效数量'}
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
                正在创建订单…
              </>
            ) : (
              <>
                继续支付
                <ArrowRight size={16} aria-hidden="true" />
              </>
            )}
          </button>
          <p className="billing-config__foot">
            <ShieldCheck size={14} aria-hidden="true" />
            <span>
              前端只提交购买数量与支付渠道；金额由后端价格目录计算，订单与额度归属于当前登录账号和 Agent。
            </span>
          </p>
        </section>

        <aside className="card billing-facts" aria-labelledby="billing-facts-title">
          <p className="eyebrow">HOW IT WORKS</p>
          <h2 id="billing-facts-title">计费规则</h2>
          <ul className="fact-list">
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <Sparkles size={16} />
              </span>
              <div>
                <strong>每账号共 3 个免费邮箱（每个 Agent 最多 1 个）</strong>
                <p>每账号最多 3 个免费邮箱，每个 Agent 最多 1 个，@agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个；@agtim.io 及超额邮箱使用已购买容量。</p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <CircleDollarSign size={16} />
              </span>
              <div>
                <strong>
                  额外 {unitCents !== null ? `${formatUsdCents(unitCents, currency)} / 个` : '价格待定'} ·{' '}
                  {termLabel}
                </strong>
                <p>先选支付渠道、再按数量下单；每 {termLabel} 为一次计费周期。</p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <Wallet size={16} />
              </span>
              <div>
                <strong>最少购买 {minQuantity} 个</strong>
                <p>
                  单次起购 {minQuantity} 个，即{' '}
                  {minTotalCents !== null ? formatUsdCents(minTotalCents, currency) : '—'} 起。
                </p>
              </div>
            </li>
            <li>
              <span className="fact-list__icon" aria-hidden="true">
                <ReceiptText size={16} />
              </span>
              <div>
                <strong>一次性年付，无自动续费</strong>
                <p>本次支付不会创建自动续费；额度用尽或到期后按需再次购买。</p>
              </div>
            </li>
          </ul>
          <div className="billing-facts__note">
            <Info size={14} aria-hidden="true" />
            <span>价格、起购数量与支付渠道均来自后端目录（GET /api/mail/plans），页面不自行设置金额。</span>
          </div>
          <button
            type="button"
            className="btn btn--ghost btn--sm billing-facts__refresh"
            onClick={() => setPlansReloadKey((value) => value + 1)}
          >
            <RefreshCw size={14} aria-hidden="true" />
            刷新价格方案
          </button>
        </aside>
      </div>
    </>
  );
}

function BillingSkeleton() {
  return (
    <div className="page-skeleton" role="status" aria-label="正在加载账单">
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="billing-grid">
        <span className="skeleton skeleton--card skeleton--tall" />
        <span className="skeleton skeleton--card skeleton--tall" />
      </div>
      <span className="sr-only">正在加载…</span>
    </div>
  );
}
