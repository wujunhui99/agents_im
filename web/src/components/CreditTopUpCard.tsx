import { useEffect, useState } from 'react';
import { CreditCard, LoaderCircle } from 'lucide-react';
import type { UserProfile } from '../api/user';
import { fetchFeatureFlags } from '../api/features';
import type { CreditAccount, CreditApi } from '../api/credit';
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
  topUpBusy = false,
  topUpError = '',
}: CreditTopUpCardProps) {
  const { formatNumber, t } = useI18n();
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [balance, setBalance] = useState<CreditAccount | null>(null);
  const [balanceState, setBalanceState] = useState<BalanceState>('idle');

  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => {
        if (!cancelled) {
          setEnabled(flags.payments_enabled);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setEnabled(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!enabled || !onPrepare) {
      return;
    }
    onPrepare();
  }, [enabled, onPrepare]);

  useEffect(() => {
    if (!enabled) {
      return;
    }
    let cancelled = false;
    setBalanceState('loading');
    creditApi
      .getBalance(profile.user_id)
      .then((account) => {
        if (cancelled) {
          return;
        }
        setBalance(account);
        setBalanceState('ready');
      })
      .catch(() => {
        if (!cancelled) {
          setBalanceState('error');
        }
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
