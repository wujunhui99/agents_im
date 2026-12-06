import { useEffect, useRef, useState } from 'react';
import { CreditCard, LoaderCircle } from 'lucide-react';
import type { UserProfile } from '../api/user';
import { cacheFeatureFlags, fetchFeatureFlags, readCachedFeatureFlags } from '../api/features';
import type { CreditAccount, CreditApi } from '../api/credit';
import { loadCreditBalance, readBalanceSnapshot } from '../features/credit/creditSnapshot';
import { CREDIT_PLANS, type CreditPlan, type CreditPlanId } from '../features/credit/creditPlans';
import { Button } from './ui/Button';
import { ListCard } from './ui/ListCard';
import { useI18n } from '../i18n';
import {
  formatCreditPointsWithUnit,
  formatCreditPrice,
  formatPointsCount,
} from '../utils/creditFormat';

type CreditTopUpCardProps = {
  profile: UserProfile;
  creditApi: CreditApi;
  /** Opens the read-only credit ledger route (`/me/credit`). */
  onOpenLedger?: () => void;
  /** Payment entry point injected by the app; receives the selected plan. */
  onTopUp?: (plan: CreditPlanId) => void;
  /** Warm a checkout session while the card is visible. */
  onPrepare?: () => void;
  /** Warms the ledger page when the row is hovered or focused. */
  onPrefetch?: () => void;
  topUpBusy?: boolean;
  topUpError?: string;
};

type BalanceState = 'idle' | 'loading' | 'ready' | 'error';

const PLAN_NAME_KEYS: Record<CreditPlanId, string> = {
  topup: 'me.credit.plan.topupName',
  starter: 'me.credit.plan.starterName',
  pro: 'me.credit.plan.proName',
};

export function CreditTopUpCard({
  profile,
  creditApi,
  onOpenLedger,
  onTopUp,
  onPrepare,
  onPrefetch,
  topUpBusy = false,
  topUpError = '',
}: CreditTopUpCardProps) {
  const { formatNumber, t } = useI18n();
  // Paint the last known flags and balance on the first frame, then revalidate.
  // The card previously waited for `/features` before it even asked for the
  // balance, which put two round trips (and a "loading" placeholder) in front of
  // the number; neither request depends on the other.
  const [initialAccount] = useState(() => readBalanceSnapshot(profile.user_id));
  const [enabled, setEnabled] = useState<boolean | null>(() => readCachedFeatureFlags()?.payments_enabled ?? null);
  const [balance, setBalance] = useState<CreditAccount | null>(initialAccount);
  const [balanceState, setBalanceState] = useState<BalanceState>(initialAccount ? 'ready' : 'idle');
  const [panelOpen, setPanelOpen] = useState(false);
  // Kept so the error state can offer an explicit retry for the plan that
  // failed; the retry simply selects that plan again with a fresh session.
  const [lastPlan, setLastPlan] = useState<CreditPlanId | null>(null);
  // Remembers which user the balance was requested for, so the null -> true
  // feature-flag transition does not fire a duplicate balance request.
  const requestedFor = useRef('');

  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => {
        if (cancelled) {
          return;
        }
        cacheFeatureFlags(flags);
        setEnabled(flags.payments_enabled);
      })
      .catch(() => {
        if (!cancelled) {
          // Keep the cached decision when the network fails; only a first visit
          // without cache falls back to hiding the card.
          setEnabled((current) => current ?? false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  // Switching accounts (or a snapshot for another user) must not keep the old
  // number on screen while the new request is in flight.
  useEffect(() => {
    if (!enabled || !onPrepare) {
      return;
    }
    onPrepare();
  }, [enabled, onPrepare]);

  useEffect(() => {
    const snapshot = readBalanceSnapshot(profile.user_id);
    requestedFor.current = '';
    setBalance(snapshot);
    setBalanceState(snapshot ? 'ready' : 'loading');
  }, [profile.user_id]);

  useEffect(() => {
    // `enabled === null` means "flags not known yet": fetch the balance in
    // parallel instead of serializing behind `/features`. A cached `false`
    // still skips the request entirely.
    if (enabled === false || requestedFor.current === profile.user_id) {
      return;
    }
    requestedFor.current = profile.user_id;
    let cancelled = false;
    setBalanceState((current) => (current === 'ready' ? 'ready' : 'loading'));
    loadCreditBalance(profile.user_id, creditApi)
      .then((account) => {
        if (cancelled) {
          return;
        }
        setBalance(account);
        setBalanceState('ready');
      })
      .catch(() => {
        if (cancelled) {
          return;
        }
        // A failed refresh keeps the cached balance; only a cold start shows
        // the error state.
        setBalanceState((current) => (current === 'ready' ? 'ready' : 'error'));
      });
    return () => {
      cancelled = true;
    };
  }, [creditApi, enabled, profile.user_id]);

  if (!enabled) {
    return null;
  }

  const pointsUnit = t('me.credit.pointsUnit');
  const balanceText =
    balanceState === 'error'
      ? t('me.credit.balanceError')
      : balanceState === 'ready' && balance
        ? formatCreditPointsWithUnit(balance.available_amount, formatNumber, pointsUnit)
        : t('me.credit.loadingBalance');

  const panelId = 'me-credit-plans';
  const titleId = 'me-credit-plans-title';

  function planPointsLine(plan: CreditPlan): string {
    const points = formatPointsCount(plan.points, formatNumber);
    return plan.kind === 'topup'
      ? t('me.credit.plan.pointsForPrice', {
          points,
          price: formatCreditPrice(plan.priceUsd, formatNumber, plan.priceFractionDigits),
        })
      : t('me.credit.plan.pointsPerMonth', { points });
  }

  function choosePlan(planId: CreditPlanId) {
    if (!onTopUp || topUpBusy) {
      return;
    }
    setLastPlan(planId);
    onTopUp(planId);
  }

  return (
    <ListCard className="me-credit-card" ariaLabel={t('me.credit.title')}>
      <div className="me-credit-row">
        <button
          type="button"
          className="md-list-item me-credit-open"
          onClick={onOpenLedger}
          onPointerEnter={onPrefetch}
          onFocus={onPrefetch}
          aria-label={t('me.credit.openAria')}
        >
          <span className="md-list-item-leading">
            <span className="action-icon action-green" aria-hidden>
              <CreditCard size={19} />
            </span>
          </span>
          <span className="md-list-item-main row-main">
            <strong>{t('me.credit.title')}</strong>
            <p className="me-credit-balance">{balanceText}</p>
          </span>
        </button>
        <div className="me-credit-topup">
          <Button
            variant="tonal"
            size="small"
            className="me-credit-action"
            onClick={() => setPanelOpen((open) => !open)}
            disabled={topUpBusy || !onTopUp}
            aria-busy={topUpBusy}
            aria-expanded={panelOpen}
            aria-controls={panelId}
            aria-label={t('me.credit.aria')}
          >
            {topUpBusy ? (
              <LoaderCircle className="me-credit-spinner" size={16} aria-hidden />
            ) : (
              <CreditCard size={16} aria-hidden />
            )}
            <span>{topUpBusy ? t('me.credit.opening') : t('me.credit.action')}</span>
          </Button>
        </div>
      </div>

      {panelOpen ? (
        <section className="me-credit-plans" id={panelId} aria-labelledby={titleId}>
          <header className="me-credit-plan-head">
            <strong id={titleId}>{t('me.credit.plan.title')}</strong>
            <p>{t('me.credit.plan.rate')}</p>
          </header>
          <div className="me-credit-plan-list">
            {CREDIT_PLANS.map((plan) => {
              const name = t(PLAN_NAME_KEYS[plan.id]);
              const pending = topUpBusy && lastPlan === plan.id;
              return (
                <button
                  key={plan.id}
                  type="button"
                  className={`me-credit-plan-option${lastPlan === plan.id ? ' is-selected' : ''}`}
                  onClick={() => choosePlan(plan.id)}
                  disabled={topUpBusy || !onTopUp}
                  aria-label={t('me.credit.plan.selectAria', { name })}
                >
                  <span className="me-credit-plan-name">
                    {name}
                    {pending ? <LoaderCircle className="me-credit-spinner" size={14} aria-hidden /> : null}
                  </span>
                  <span className="me-credit-plan-points">{planPointsLine(plan)}</span>
                  {plan.kind === 'subscription' ? (
                    <span className="me-credit-plan-price">
                      {t('me.credit.plan.pricePerMonth', {
                        price: formatCreditPrice(plan.priceUsd, formatNumber, plan.priceFractionDigits),
                      })}
                    </span>
                  ) : (
                    <span className="me-credit-plan-meta">
                      {t('me.credit.plan.validity', { months: plan.validityMonths })}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
          <p className="me-credit-plan-note">{t('me.credit.plan.subscriptionExpiry')}</p>
          {topUpError ? (
            <div className="me-credit-plan-error">
              <p className="form-error" role="alert">
                {topUpError}
              </p>
              {lastPlan ? (
                <Button
                  variant="tonal"
                  size="small"
                  onClick={() => choosePlan(lastPlan)}
                  disabled={topUpBusy}
                >
                  {t('me.credit.plan.retry')}
                </Button>
              ) : null}
            </div>
          ) : null}
        </section>
      ) : null}

      {!panelOpen && topUpError ? (
        <p className="me-credit-error form-error" role="alert">
          {topUpError}
        </p>
      ) : null}
    </ListCard>
  );
}
