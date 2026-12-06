import { useEffect, useRef, useState } from 'react';
import { CreditCard, LoaderCircle } from 'lucide-react';
import type { UserProfile } from '../api/user';
import { cacheFeatureFlags, fetchFeatureFlags, readCachedFeatureFlags } from '../api/features';
import type { CreditAccount, CreditApi } from '../api/credit';
import { loadCreditBalance, readBalanceSnapshot } from '../features/credit/creditSnapshot';
import { Button } from './ui/Button';
import { ListCard } from './ui/ListCard';
import { useI18n } from '../i18n';
import { formatCreditAmount } from '../utils/creditFormat';

type CreditTopUpCardProps = {
  profile: UserProfile;
  creditApi: CreditApi;
  /** Opens the read-only credit ledger route (`/me/credit`). */
  onOpenLedger?: () => void;
  /** Payment entry point injected by the app (official Waffo SDK goes here). */
  onTopUp?: () => void;
  /** Warm a checkout session while the card is visible. */
  onPrepare?: () => void;
  /** Warms the ledger page when the row is hovered or focused. */
  onPrefetch?: () => void;
  topUpBusy?: boolean;
  topUpError?: string;
};

type BalanceState = 'idle' | 'loading' | 'ready' | 'error';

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

  const balanceText =
    balanceState === 'error'
      ? t('me.credit.balanceError')
      : balanceState === 'ready' && balance
        ? formatCreditAmount(balance.available_amount, formatNumber, balance.currency)
        : t('me.credit.loadingBalance');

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
            onClick={onTopUp}
            disabled={topUpBusy || !onTopUp}
            aria-busy={topUpBusy}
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
      {topUpError ? (
        <p className="me-credit-error form-error" role="alert">
          {topUpError}
        </p>
      ) : null}
    </ListCard>
  );
}
