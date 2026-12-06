import { useEffect, useId, useRef, useState } from 'react';
import { CreditCard, LoaderCircle } from 'lucide-react';
import type { UserProfile } from '../api/user';
import { cacheFeatureFlags, fetchFeatureFlags, readCachedFeatureFlags } from '../api/features';
import type { CreditAccount, CreditApi } from '../api/credit';
import {
  CREDIT_REQUEST_TIMEOUT_MS,
  loadCreditBalance,
  readBalanceSnapshot,
} from '../features/credit/creditSnapshot';
import {
  SUBSCRIPTION_PLANS,
  sameSelection,
  type CreditTopUpSelection,
  type SubscriptionPlanId,
} from '../features/credit/creditPlans';
import {
  TOPUP_MAX_USD,
  TOPUP_MIN_USD,
  TOPUP_VALIDITY_MONTHS,
  parseTopUpAmount,
  type TopUpAmountError,
} from '../features/credit/topUpAmount';
import { Button } from './ui/Button';
import { ListCard } from './ui/ListCard';
import { TextField } from './ui/TextField';
import { useI18n, type TranslationKey } from '../i18n';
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
  /** Payment entry point injected by the app; receives the chosen amount or plan. */
  onTopUp?: (selection: CreditTopUpSelection) => void;
  /** Warms the ledger page when the row is hovered or focused. */
  onPrefetch?: () => void;
  topUpBusy?: boolean;
  topUpError?: string;
};

type BalanceState = 'idle' | 'loading' | 'ready' | 'error';

// The loader rejects after CREDIT_REQUEST_TIMEOUT_MS. This second, slightly
// later guard guarantees a terminal state even if a future loader path loses
// the rejection (for example a custom creditApi that never settles).
const BALANCE_LOADING_WATCHDOG_MS = CREDIT_REQUEST_TIMEOUT_MS + 1_000;

const SUBSCRIPTION_NAME_KEYS: Record<SubscriptionPlanId, TranslationKey> = {
  starter: 'me.credit.plan.starterName',
  pro: 'me.credit.plan.proName',
};

const AMOUNT_ERROR_KEYS: Record<TopUpAmountError, TranslationKey> = {
  required: 'me.credit.plan.amountRequired',
  format: 'me.credit.plan.amountFormat',
  precision: 'me.credit.plan.amountPrecision',
  min: 'me.credit.plan.amountMin',
  max: 'me.credit.plan.amountMax',
};

export function CreditTopUpCard({
  profile,
  creditApi,
  onOpenLedger,
  onTopUp,
  onPrefetch,
  topUpBusy = false,
  topUpError = '',
}: CreditTopUpCardProps) {
  const { formatNumber, t } = useI18n();
  // Paint the last known flags and balance on the first frame, then revalidate.
  const [initialAccount] = useState(() => readBalanceSnapshot(profile.user_id));
  const [enabled, setEnabled] = useState<boolean | null>(() => readCachedFeatureFlags()?.payments_enabled ?? null);
  const [balance, setBalance] = useState<CreditAccount | null>(initialAccount);
  const [balanceState, setBalanceState] = useState<BalanceState>(initialAccount ? 'ready' : 'idle');
  const [panelOpen, setPanelOpen] = useState(false);
  const [amountInput, setAmountInput] = useState('');
  // Validation stays quiet until the user types or presses the pay button.
  const [amountTouched, setAmountTouched] = useState(false);
  // Kept so the error state can offer an explicit retry for the exact
  // selection that failed (including a custom top-up amount).
  const [lastSelection, setLastSelection] = useState<CreditTopUpSelection | null>(null);
  const amountInputId = useId();
  const amountHelpId = useId();
  const amountErrorId = useId();
  // Bumped by the error-state retry button; every bump starts a fresh request.
  const [balanceRetry, setBalanceRetry] = useState(0);
  // Drops responses that belong to a superseded user/retry; unlike the old
  // "requestedFor" guard it never suppresses the replacement request.
  const balanceRequestSeq = useRef(0);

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
    const snapshot = readBalanceSnapshot(profile.user_id);
    setBalance(snapshot);
    setBalanceState(snapshot ? 'ready' : 'loading');
  }, [profile.user_id]);

  useEffect(() => {
    // `enabled === null` means "flags not known yet": fetch the balance in
    // parallel instead of serializing behind `/features`. A cached `false`
    // still skips the request entirely.
    if (enabled === false) {
      return;
    }
    const seq = balanceRequestSeq.current + 1;
    balanceRequestSeq.current = seq;
    let cancelled = false;
    setBalanceState((current) => (current === 'ready' ? 'ready' : 'loading'));
    loadCreditBalance(profile.user_id, creditApi)
      .then((account) => {
        // A newer effect run (flag change, retry, account switch) owns the
        // state now. Crucially, that newer run re-issues the request and is
        // not blocked by a "requestedFor" marker from the cancelled run: the
        // old code could cancel the only in-flight request and then return
        // early, leaving the card on "loading" forever.
        if (cancelled || balanceRequestSeq.current !== seq) {
          return;
        }
        setBalance(account);
        setBalanceState('ready');
      })
      .catch(() => {
        if (cancelled || balanceRequestSeq.current !== seq) {
          return;
        }
        // A failed refresh keeps the cached balance; only a cold start shows
        // the error state.
        setBalanceState((current) => (current === 'ready' ? 'ready' : 'error'));
      });
    return () => {
      cancelled = true;
    };
  }, [balanceRetry, creditApi, enabled, profile.user_id]);

  // Terminal-state guarantee: the card must never stay on "loading" because a
  // request or a promise handler was lost.
  useEffect(() => {
    if (balanceState !== 'loading') {
      return;
    }
    const timer = window.setTimeout(() => {
      setBalanceState((current) => (current === 'loading' ? 'error' : current));
    }, BALANCE_LOADING_WATCHDOG_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [balanceRetry, balanceState, profile.user_id]);

  function retryBalance() {
    setBalanceRetry((value) => value + 1);
  }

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
  const parsedAmount = parseTopUpAmount(amountInput);
  const amountError = parsedAmount.ok ? null : t(AMOUNT_ERROR_KEYS[parsedAmount.error], {
    min: TOPUP_MIN_USD,
    max: TOPUP_MAX_USD,
  });
  const showAmountError = amountTouched && amountError !== null;
  const normalizedAmount = parsedAmount.ok ? parsedAmount.value : null;
  const topUpPrice = normalizedAmount
    ? formatCreditPrice(normalizedAmount.cents / 100, formatNumber, 2)
    : '';
  const topUpPoints = normalizedAmount
    ? formatPointsCount(normalizedAmount.points, formatNumber)
    : '';
  const topUpPending = topUpBusy && sameSelection(lastSelection, { plan: 'topup', amountUsd: normalizedAmount?.amountUsd ?? '' });
  const amountHelpText = normalizedAmount
    ? t('me.credit.plan.payPreview', { price: topUpPrice, points: topUpPoints })
    : t('me.credit.plan.amountHint', { min: TOPUP_MIN_USD, max: TOPUP_MAX_USD });

  function startCheckout(selection: CreditTopUpSelection) {
    if (!onTopUp || topUpBusy) {
      return;
    }
    setLastSelection(selection);
    onTopUp(selection);
  }

  function submitTopUp() {
    setAmountTouched(true);
    if (!normalizedAmount) {
      return;
    }
    startCheckout({ plan: 'topup', amountUsd: normalizedAmount.amountUsd });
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
          {balanceState === 'error' ? (
            <Button
              variant="text"
              size="small"
              className="me-credit-retry"
              onClick={retryBalance}
              aria-label={t('me.credit.balanceRetryAria')}
            >
              {t('me.credit.retry')}
            </Button>
          ) : null}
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

          <div
            className={`me-credit-topup-custom${lastSelection?.plan === 'topup' ? ' is-selected' : ''}`}
          >
            <div className="me-credit-topup-custom-head">
              <strong>{t('me.credit.plan.topupName')}</strong>
              <span>{t('me.credit.plan.validity', { months: TOPUP_VALIDITY_MONTHS })}</span>
            </div>
            <div className="me-credit-amount-row">
              <TextField
                id={amountInputId}
                label={t('me.credit.plan.amountLabel')}
                hideLabel
                fieldClassName="me-credit-amount-field"
                leadingIcon={<span aria-hidden>$</span>}
                inputMode="decimal"
                autoComplete="off"
                placeholder={t('me.credit.plan.amountPlaceholder', {
                  min: TOPUP_MIN_USD,
                  max: TOPUP_MAX_USD,
                })}
                value={amountInput}
                onChange={(event) => {
                  setAmountInput(event.target.value);
                  setAmountTouched(true);
                }}
                onBlur={() => setAmountTouched(true)}
                disabled={topUpBusy}
                aria-invalid={showAmountError}
                aria-describedby={`${amountHelpId}${showAmountError ? ` ${amountErrorId}` : ''}`}
              />
              <Button
                variant="filled"
                size="small"
                className="me-credit-amount-submit"
                onClick={submitTopUp}
                disabled={topUpBusy || !normalizedAmount || !onTopUp}
                aria-busy={topUpPending}
                aria-label={
                  normalizedAmount
                    ? t('me.credit.plan.topUpAria', { price: topUpPrice })
                    : t('me.credit.plan.topUpAction')
                }
              >
                {topUpPending ? (
                  <LoaderCircle className="me-credit-spinner" size={16} aria-hidden />
                ) : null}
                <span>{t('me.credit.plan.topUpAction')}</span>
              </Button>
            </div>
            <p className="me-credit-amount-points" aria-live="polite">
              {normalizedAmount ? t('me.credit.plan.pointsPreview', { points: topUpPoints }) : ''}
            </p>
            <p className="me-credit-amount-help" id={amountHelpId}>
              {amountHelpText}
            </p>
            {showAmountError ? (
              <p className="form-error me-credit-amount-error" id={amountErrorId} role="alert">
                {amountError}
              </p>
            ) : null}
          </div>

          <div className="me-credit-plan-list">
            {SUBSCRIPTION_PLANS.map((plan) => {
              const name = t(SUBSCRIPTION_NAME_KEYS[plan.id]);
              const pending = topUpBusy && lastSelection?.plan === plan.id;
              return (
                <button
                  key={plan.id}
                  type="button"
                  className={`me-credit-plan-option${lastSelection?.plan === plan.id ? ' is-selected' : ''}`}
                  onClick={() => startCheckout({ plan: plan.id })}
                  disabled={topUpBusy || !onTopUp}
                  aria-label={t('me.credit.plan.selectAria', { name })}
                >
                  <span className="me-credit-plan-name">
                    {name}
                    {pending ? <LoaderCircle className="me-credit-spinner" size={14} aria-hidden /> : null}
                  </span>
                  <span className="me-credit-plan-points">
                    {t('me.credit.plan.pointsPerMonth', {
                      points: formatPointsCount(plan.points, formatNumber),
                    })}
                  </span>
                  <span className="me-credit-plan-price">
                    {t('me.credit.plan.pricePerMonth', {
                      price: formatCreditPrice(plan.priceUsd, formatNumber, plan.priceFractionDigits),
                    })}
                  </span>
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
              {lastSelection ? (
                <Button
                  variant="tonal"
                  size="small"
                  onClick={() => startCheckout(lastSelection)}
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
