import { useCallback, useEffect, useRef, useState } from 'react';
import { CreditCard, LoaderCircle, Minus, Plus } from 'lucide-react';
import type { UserProfile } from '../api/user';
import type { CreditAccount, CreditApi, CreditLedgerEntry } from '../api/credit';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { ListCard } from '../components/ui/ListCard';
import { useI18n } from '../i18n';
import { creditAmountWithSign, formatCreditAmount, isCreditIncome } from '../utils/creditFormat';

type CreditLedgerPageProps = {
  profile: UserProfile;
  creditApi: CreditApi;
};

const LEDGER_PAGE_SIZE = 20;

type LoadState = 'loading' | 'ready' | 'error';

export function CreditLedgerPage({ profile, creditApi }: CreditLedgerPageProps) {
  const { formatDate, formatNumber, t, has } = useI18n();
  const [account, setAccount] = useState<CreditAccount | null>(null);
  const [balanceState, setBalanceState] = useState<LoadState>('loading');
  const [items, setItems] = useState<CreditLedgerEntry[]>([]);
  const [nextCursor, setNextCursor] = useState('');
  const [listState, setListState] = useState<LoadState>('loading');
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState('');
  // Invalidates in-flight responses after a retry or unmount.
  const requestSeq = useRef(0);

  const loadInitial = useCallback(async () => {
    const seq = requestSeq.current + 1;
    requestSeq.current = seq;
    setListState('loading');
    setBalanceState('loading');
    setMoreError('');
    setItems([]);
    setNextCursor('');

    void creditApi
      .getBalance(profile.user_id)
      .then((result) => {
        if (requestSeq.current !== seq) {
          return;
        }
        setAccount(result);
        setBalanceState('ready');
      })
      .catch(() => {
        if (requestSeq.current === seq) {
          setBalanceState('error');
        }
      });

    try {
      const page = await creditApi.getLedger(profile.user_id, { limit: LEDGER_PAGE_SIZE });
      if (requestSeq.current !== seq) {
        return;
      }
      setItems(page.items);
      setNextCursor(page.next_cursor ?? '');
      setListState('ready');
    } catch {
      if (requestSeq.current === seq) {
        setListState('error');
      }
    }
  }, [creditApi, profile.user_id]);

  useEffect(() => {
    void loadInitial();
    return () => {
      requestSeq.current += 1;
    };
  }, [loadInitial]);

  async function loadMore() {
    if (loadingMore || !nextCursor) {
      return;
    }
    const seq = requestSeq.current;
    setLoadingMore(true);
    setMoreError('');
    try {
      const page = await creditApi.getLedger(profile.user_id, {
        limit: LEDGER_PAGE_SIZE,
        cursor: nextCursor,
      });
      if (requestSeq.current !== seq) {
        return;
      }
      setItems((current) => {
        const seen = new Set(current.map((entry) => entry.tx_id));
        return [...current, ...page.items.filter((entry) => !seen.has(entry.tx_id))];
      });
      setNextCursor(page.next_cursor ?? '');
    } catch {
      if (requestSeq.current === seq) {
        setMoreError(t('me.credit.loadMoreFailed'));
      }
    } finally {
      if (requestSeq.current === seq) {
        setLoadingMore(false);
      }
    }
  }

  const currency = account?.currency || 'USD';
  const balanceText =
    balanceState === 'ready' && account
      ? formatCreditAmount(account.available_amount, formatNumber, currency)
      : balanceState === 'error'
        ? '—'
        : t('me.credit.loadingBalance');

  return (
    <div className="page-stack credit-page">
      <Card className="credit-balance-card" variant="elevated" ariaLabel={t('me.credit.balance')}>
        <div className="credit-balance-main">
          <span className="credit-balance-icon" aria-hidden>
            <CreditCard size={24} strokeWidth={2.1} />
          </span>
          <div className="credit-balance-copy">
            <span className="credit-balance-label">{t('me.credit.balance')}</span>
            <strong className="credit-balance-value">{balanceText}</strong>
            {balanceState === 'error' ? (
              <p className="form-error" role="alert">
                {t('me.credit.balanceError')}
              </p>
            ) : null}
            {account?.next_expiry_at ? (
              <p className="credit-balance-expiry">
                {t('me.credit.nextExpiry', {
                  date: formatDate(account.next_expiry_at, { year: 'numeric', month: '2-digit', day: '2-digit' }),
                })}
              </p>
            ) : null}
          </div>
        </div>
        {account ? (
          <div className="credit-balance-split">
            <div>
              <span>{t('me.credit.permanent')}</span>
              <strong>{formatCreditAmount(account.permanent_available ?? '0', formatNumber, currency)}</strong>
            </div>
            <div>
              <span>{t('me.credit.expiring')}</span>
              <strong>{formatCreditAmount(account.expiring_available ?? '0', formatNumber, currency)}</strong>
            </div>
          </div>
        ) : null}
      </Card>

      <section className="credit-ledger-section" aria-labelledby="credit-ledger-heading">
        <header className="credit-ledger-header">
          <h2 id="credit-ledger-heading">{t('me.credit.ledgerTitle')}</h2>
        </header>

        {listState === 'loading' ? (
          <ListCard className="credit-ledger-card">
            <p className="credit-state" role="status">
              {t('me.credit.loading')}
            </p>
          </ListCard>
        ) : null}

        {listState === 'error' ? (
          <ListCard className="credit-ledger-card">
            <div className="credit-state credit-state-error">
              <p className="form-error" role="alert">
                {t('me.credit.loadFailed')}
              </p>
              <Button variant="tonal" size="small" onClick={() => void loadInitial()}>
                {t('me.credit.retry')}
              </Button>
            </div>
          </ListCard>
        ) : null}

        {listState === 'ready' && items.length === 0 ? (
          <ListCard className="credit-ledger-card">
            <p className="credit-state">{t('me.credit.empty')}</p>
          </ListCard>
        ) : null}

        {items.length > 0 ? (
          <ListCard className="credit-ledger-card" ariaLabel={t('me.credit.ledgerTitle')}>
            <ul className="credit-ledger-list">
              {items.map((entry) => {
                const income = isCreditIncome(entry);
                const reason =
                  entry.reason?.trim() ||
                  (has(`me.credit.biz.${entry.biz_type}`)
                    ? t(`me.credit.biz.${entry.biz_type}`)
                    : entry.biz_type);
                return (
                  <li className="credit-ledger-row" key={entry.tx_id}>
                    <span
                      className={`credit-ledger-icon${income ? ' is-income' : ' is-expense'}`}
                      aria-hidden
                    >
                      {income ? <Plus size={18} /> : <Minus size={18} />}
                    </span>
                    <div className="credit-ledger-main">
                      <div className="credit-ledger-amount-line">
                        <strong className={`credit-ledger-amount${income ? ' is-income' : ' is-expense'}`}>
                          {creditAmountWithSign(entry, formatNumber, currency)}
                        </strong>
                        <span className="credit-ledger-direction">
                          {income ? t('me.credit.income') : t('me.credit.expense')}
                        </span>
                      </div>
                      <p className="credit-ledger-meta">
                        <time dateTime={entry.created_at}>{formatDate(entry.created_at)}</time>
                        <span aria-hidden> · </span>
                        <span>{reason}</span>
                      </p>
                    </div>
                    <div className="credit-ledger-balance">
                      <span>{t('me.credit.balanceAfter')}</span>
                      <strong>{formatCreditAmount(entry.balance_after, formatNumber, currency)}</strong>
                    </div>
                  </li>
                );
              })}
            </ul>
          </ListCard>
        ) : null}

        {nextCursor ? (
          <div className="credit-load-more">
            <Button variant="tonal" onClick={() => void loadMore()} disabled={loadingMore}>
              {loadingMore ? (
                <LoaderCircle className="me-credit-spinner" size={16} aria-hidden />
              ) : null}
              <span>{loadingMore ? t('me.credit.loading') : t('me.credit.loadMore')}</span>
            </Button>
            {moreError ? (
              <p className="form-error" role="alert">
                {moreError}
              </p>
            ) : null}
          </div>
        ) : null}
      </section>
    </div>
  );
}
