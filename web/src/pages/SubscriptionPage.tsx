import { useCallback, useEffect, useState } from 'react';
import { CreditCard } from 'lucide-react';
import type {
  Subscription,
  SubscriptionApi,
  SubscriptionCatalog,
  SubscriptionOverview,
  SubscriptionPlan,
} from '../api/subscription';
import { catalogPlanName, planRank } from '../api/subscription';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { ConfirmDialog } from '../components/ui/ConfirmDialog';
import { ErrorState } from '../components/ui/ErrorState';
import { useI18n } from '../i18n';

type SubscriptionPageProps = {
  api: SubscriptionApi;
  /** Opens a hosted checkout or billing portal; tests inject a stub. */
  launchExternal?: (url: string) => void;
};

type ConfirmState = {
  kind: 'upgrade' | 'downgrade' | 'cancel' | 'cancel_checkout';
  plan?: SubscriptionPlan;
};

type CheckoutStatus = 'none' | 'polling' | 'active' | 'timeout' | 'canceled';
type LoadState = 'loading' | 'ready' | 'error';

const CHECKOUT_POLL_INTERVAL_MS = 3000;
const CHECKOUT_MAX_POLLS = 20;

function isHttpUrl(value: string | null | undefined): value is string {
  if (!value) {
    return false;
  }
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:';
  } catch {
    return false;
  }
}

function subscriptionStatus(subscription: Subscription | null): string {
  return (subscription?.status ?? '').trim().toLowerCase();
}

/** Only a real active (or cancel-scheduled) subscription counts as activated. */
function isPaidActiveStatus(status: string): boolean {
  return status === 'active' || status === 'scheduled_cancel';
}

/** Any subscription other than a finished (canceled/expired) or pending one. */
function isLiveSubscription(subscription: Subscription | null): boolean {
  const status = subscriptionStatus(subscription);
  if (!subscription || status === '' || status === 'pending') {
    return false;
  }
  return status !== 'canceled' && status !== 'expired';
}

function isPendingSubscription(subscription: Subscription | null): boolean {
  return subscription !== null && subscriptionStatus(subscription) === 'pending';
}

function readCheckoutQuery(): Exclude<CheckoutStatus, 'active' | 'timeout'> {
  try {
    const value = new URLSearchParams(window.location.search).get('checkout');
    if (value === 'success') {
      return 'polling';
    }
    if (value === 'cancel') {
      return 'canceled';
    }
  } catch {
    // Ignore malformed URLs; treat as a normal visit.
  }
  return 'none';
}

export function SubscriptionPage({ api, launchExternal }: SubscriptionPageProps) {
  const { formatDate, has, t, translateError } = useI18n();
  const [catalog, setCatalog] = useState<SubscriptionCatalog | null>(null);
  const [catalogState, setCatalogState] = useState<LoadState>('loading');
  const [overview, setOverview] = useState<SubscriptionOverview | null>(null);
  const [overviewState, setOverviewState] = useState<LoadState>('loading');
  const [actionError, setActionError] = useState('');
  const [actionNotice, setActionNotice] = useState('');
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<ConfirmState | null>(null);
  const [checkoutStatus, setCheckoutStatus] = useState<CheckoutStatus>(() => readCheckoutQuery());

  const launch = (url: string) => {
    if (launchExternal) {
      launchExternal(url);
      return;
    }
    window.location.assign(url);
  };

  const loadCatalog = useCallback(
    async (signal?: AbortSignal) => {
      setCatalogState((current) => (current === 'ready' ? 'ready' : 'loading'));
      try {
        const next = await api.getPlans({ signal });
        if (signal?.aborted) {
          return;
        }
        setCatalog(next);
        setCatalogState('ready');
      } catch (error) {
        if (signal?.aborted) {
          return;
        }
        setCatalogState((current) => (current === 'ready' ? 'ready' : 'error'));
        setActionError(translateError(error, 'me.subscription.loadFailed'));
      }
    },
    [api, translateError],
  );

  const loadOverview = useCallback(
    async (options: { signal?: AbortSignal } = {}) => {
      const { signal } = options;
      setOverviewState((current) => (current === 'ready' ? 'ready' : 'loading'));
      try {
        const next = await api.getSubscription({ signal });
        if (signal?.aborted) {
          return;
        }
        setOverview(next);
        setOverviewState('ready');
      } catch (error) {
        if (signal?.aborted) {
          return;
        }
        setOverviewState((current) => (current === 'ready' ? 'ready' : 'error'));
        setActionError(translateError(error, 'me.subscription.loadFailed'));
      }
    },
    [api, translateError],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadCatalog(controller.signal);
    void loadOverview({ signal: controller.signal });
    return () => controller.abort();
  }, [loadCatalog, loadOverview]);

  // A checkout return lands on ?checkout=success while the webhook may still be
  // processing. Poll GET /c/payment/subscription until the subscription is actually active;
  // never claim success from the query parameter alone.
  useEffect(() => {
    if (checkoutStatus !== 'polling') {
      return undefined;
    }
    let cancelled = false;
    let attempts = 0;
    let timer: number | undefined;

    const poll = async () => {
      attempts += 1;
      try {
        const next = await api.getSubscription();
        if (cancelled) {
          return;
        }
        setOverview(next);
        setOverviewState('ready');
        if (isPaidActiveStatus(subscriptionStatus(next.subscription))) {
          setCheckoutStatus('active');
          return;
        }
      } catch {
        if (cancelled) {
          return;
        }
        // Keep polling until the attempt budget is exhausted; the page still
        // shows an explicit pending/timeout message rather than fake success.
      }
      if (attempts >= CHECKOUT_MAX_POLLS) {
        setCheckoutStatus('timeout');
        return;
      }
      timer = window.setTimeout(() => {
        void poll();
      }, CHECKOUT_POLL_INTERVAL_MS);
    };

    timer = window.setTimeout(() => {
      void poll();
    }, CHECKOUT_POLL_INTERVAL_MS);
    return () => {
      cancelled = true;
      if (timer !== undefined) {
        window.clearTimeout(timer);
      }
    };
  }, [checkoutStatus, api]);

  useEffect(() => {
    if (checkoutStatus !== 'polling') {
      return;
    }
    if (overview && isPaidActiveStatus(subscriptionStatus(overview.subscription))) {
      setCheckoutStatus('active');
    }
  }, [checkoutStatus, overview]);

  async function refreshOverviewAfterAction() {
    try {
      const next = await api.getSubscription();
      setOverview(next);
      setOverviewState('ready');
    } catch (error) {
      setActionError(translateError(error, 'me.subscription.loadFailed'));
    }
  }

  async function runAction(key: string, run: () => Promise<void>) {
    if (busyAction !== null) {
      return;
    }
    setBusyAction(key);
    setActionError('');
    setActionNotice('');
    try {
      await run();
    } catch (error) {
      setActionError(translateError(error, 'me.subscription.actionFailed'));
    } finally {
      setBusyAction(null);
    }
  }

  const subscription = overview?.subscription ?? null;
  const status = subscriptionStatus(subscription);
  const live = isLiveSubscription(subscription);
  const pending = isPendingSubscription(subscription);
  const cancelScheduled = Boolean(subscription?.cancel_at_period_end) || status === 'scheduled_cancel';

  const planName = (code: string | null | undefined) => {
    const normalized = (code ?? '').trim();
    if (normalized === '') {
      return '';
    }
    return catalogPlanName(normalized, catalog) || normalized;
  };

  const statusLabel = (value: string) => {
    const key = 'me.subscription.status.' + value;
    return has(key) ? t(key) : t('me.subscription.status.unknown');
  };

  const periodEndText = subscription?.current_period_end
    ? formatDate(subscription.current_period_end, { year: 'numeric', month: 'short', day: 'numeric' }) ||
      t('me.subscription.dateUnavailable')
    : t('me.subscription.dateUnavailable');

  async function startCheckout(plan: SubscriptionPlan) {
    await runAction('checkout:' + plan.code, async () => {
      const result = await api.createCheckout(plan.code);
      setOverview((current) => (current ? { ...current, subscription: result.subscription } : current));
      if (!isHttpUrl(result.checkout_url)) {
        setActionError(t('me.subscription.invalidUrl'));
        return;
      }
      launch(result.checkout_url);
    });
  }

  function continueCheckout() {
    const url = subscription?.checkout_url;
    if (!isHttpUrl(url)) {
      setActionError(t('me.subscription.checkoutMissingUrl'));
      return;
    }
    launch(url);
  }

  function planAction(plan: SubscriptionPlan): {
    action: 'subscribe' | 'upgrade' | 'downgrade' | 'current' | 'pending' | 'unavailable' | 'continue';
    label: string;
    disabled: boolean;
  } {
    if (pending) {
      if (subscription?.plan === plan.code) {
        return { action: 'continue', label: t('me.subscription.continueCheckout'), disabled: false };
      }
      return { action: 'pending', label: t('me.subscription.action.pending'), disabled: true };
    }
    if (!plan.available) {
      return { action: 'unavailable', label: t('me.subscription.action.unavailable'), disabled: true };
    }
    if (!live) {
      return { action: 'subscribe', label: t('me.subscription.action.subscribe'), disabled: false };
    }
    if (plan.code === subscription?.plan) {
      return { action: 'current', label: t('me.subscription.action.current'), disabled: true };
    }
    if (planRank(plan.code) > planRank(subscription?.plan)) {
      return { action: 'upgrade', label: t('me.subscription.action.upgrade'), disabled: false };
    }
    return { action: 'downgrade', label: t('me.subscription.action.downgrade'), disabled: false };
  }

  function handlePlanClick(plan: SubscriptionPlan) {
    const { action } = planAction(plan);
    if (action === 'subscribe') {
      void startCheckout(plan);
      return;
    }
    if (action === 'continue') {
      continueCheckout();
      return;
    }
    if (action === 'upgrade' || action === 'downgrade') {
      setConfirm({ kind: action, plan });
    }
  }

  async function handleConfirm() {
    const current = confirm;
    if (!current || busyAction !== null) {
      return;
    }
    if (current.kind === 'cancel_checkout') {
      await runAction('cancel-checkout', async () => {
        const result = await api.cancel();
        setCheckoutStatus('none');
        setOverview((prev) => (prev ? { ...prev, subscription: result.subscription } : prev));
        setActionNotice(t('me.subscription.success.checkoutCanceled'));
        await refreshOverviewAfterAction();
      });
    } else if (current.kind === 'cancel') {
      await runAction('cancel', async () => {
        const result = await api.cancel();
        setOverview((prev) => (prev ? { ...prev, subscription: result.subscription } : prev));
        setActionNotice(t('me.subscription.success.canceled'));
        await refreshOverviewAfterAction();
      });
    } else if (current.plan) {
      const plan = current.plan;
      const kind = current.kind;
      await runAction(kind + ':' + plan.code, async () => {
        const result = await api.upgrade(plan.code);
        setOverview((prev) => (prev ? { ...prev, subscription: result.subscription } : prev));
        setActionNotice(
          kind === 'upgrade' ? t('me.subscription.success.upgraded') : t('me.subscription.success.downgraded'),
        );
        await refreshOverviewAfterAction();
      });
    }
    setConfirm(null);
  }

  async function handleResume() {
    await runAction('resume', async () => {
      const result = await api.resume();
      setOverview((prev) => (prev ? { ...prev, subscription: result.subscription } : prev));
      setActionNotice(t('me.subscription.success.resumed'));
      await refreshOverviewAfterAction();
    });
  }

  async function handlePortal() {
    await runAction('portal', async () => {
      try {
        const result = await api.getPortal();
        if (!isHttpUrl(result.url)) {
          setActionError(t('me.subscription.portalMissingUrl'));
          return;
        }
        launch(result.url);
      } catch (error) {
        setActionError(translateError(error, 'me.subscription.portalFailed'));
      }
    });
  }

  const confirmPlanLabel = confirm?.plan ? planName(confirm.plan.code) : '';
  const confirmTitle =
    confirm?.kind === 'upgrade'
      ? t('me.subscription.confirm.upgradeTitle')
      : confirm?.kind === 'downgrade'
        ? t('me.subscription.confirm.downgradeTitle')
        : confirm?.kind === 'cancel_checkout'
          ? t('me.subscription.confirm.cancelCheckoutTitle')
          : t('me.subscription.confirm.cancelTitle');
  const confirmDescription =
    confirm?.kind === 'upgrade'
      ? t('me.subscription.confirm.upgradeDescription', { plan: confirmPlanLabel })
      : confirm?.kind === 'downgrade'
        ? t('me.subscription.confirm.downgradeDescription', { plan: confirmPlanLabel })
        : confirm?.kind === 'cancel_checkout'
          ? t('me.subscription.confirm.cancelCheckoutDescription')
          : t('me.subscription.confirm.cancelDescription');
  const confirmLabel =
    confirm?.kind === 'upgrade'
      ? t('me.subscription.confirm.upgradeConfirm')
      : confirm?.kind === 'downgrade'
        ? t('me.subscription.confirm.downgradeConfirm')
        : confirm?.kind === 'cancel_checkout'
          ? t('me.subscription.confirm.cancelCheckoutConfirm')
          : t('me.subscription.confirm.cancelConfirm');

  return (
    <div className="page-stack subscription-page">
      {checkoutStatus !== 'none' ? (
        <p className={'subscription-checkout-notice subscription-checkout-' + checkoutStatus} role="status">
          {checkoutStatus === 'polling'
            ? t('me.subscription.checkoutPending')
            : checkoutStatus === 'active'
              ? t('me.subscription.checkoutSuccess')
              : checkoutStatus === 'canceled'
                ? t('me.subscription.checkoutCanceled')
                : t('me.subscription.checkoutStillPending')}
        </p>
      ) : null}

      {actionError ? (
        <p className="form-error subscription-action-error" role="alert">
          {actionError}
        </p>
      ) : null}
      {actionNotice ? (
        <p className="subscription-action-notice" role="status">
          {actionNotice}
        </p>
      ) : null}

      {overviewState === 'loading' && !overview ? (
        <p className="subscription-loading" role="status">
          {t('me.subscription.loading')}
        </p>
      ) : overviewState === 'error' && !overview ? (
        <ErrorState
          title={t('me.subscription.loadFailed')}
          retryLabel={t('me.subscription.retry')}
          onRetry={() => {
            setActionError('');
            void loadOverview();
          }}
        />
      ) : overview ? (
        <>
          <Card
            className="subscription-current-card"
            variant="elevated"
            ariaLabel={t('me.subscription.currentTitle')}
          >
            <div className="subscription-current-head">
              <span className="subscription-current-icon" aria-hidden>
                <CreditCard size={24} strokeWidth={2.1} />
              </span>
              <div className="subscription-current-copy">
                <h2>{t('me.subscription.currentTitle')}</h2>
                {subscription ? (
                  <>
                    <strong className="subscription-current-plan">
                      {t('me.subscription.currentPlan', { plan: planName(subscription.plan) })}
                    </strong>
                    <span className={'subscription-status subscription-status-' + (status || 'unknown')}>
                      {statusLabel(status)}
                    </span>
                  </>
                ) : (
                  <p className="subscription-empty">{t('me.subscription.noSubscription')}</p>
                )}
              </div>
            </div>

            {subscription && live ? (
              <p className="subscription-date">
                {status === 'scheduled_cancel' || cancelScheduled
                  ? t('me.subscription.endsOn', { date: periodEndText })
                  : t('me.subscription.renewsOn', { date: periodEndText })}
              </p>
            ) : null}
            {subscription && !live && status !== 'pending' ? (
              <p className="subscription-date">{t('me.subscription.endsOn', { date: periodEndText })}</p>
            ) : null}

            {pending ? (
              <p className="subscription-pending-notice" role="status">
                {t('me.subscription.pendingNotice', { plan: planName(subscription?.plan) })}
              </p>
            ) : null}
            {subscription?.pending_plan ? (
              <p className="subscription-pending-notice">
                {t('me.subscription.pendingDowngrade', {
                  plan: planName(subscription.pending_plan),
                  date: periodEndText,
                })}
              </p>
            ) : null}
            {subscription && cancelScheduled ? (
              <p className="subscription-cancel-notice">
                {t('me.subscription.cancelScheduled', { date: periodEndText })}
              </p>
            ) : null}

            {subscription ? (
              <div className="subscription-actions">
                {pending ? (
                  <>
                    <Button variant="filled" onClick={continueCheckout} disabled={busyAction !== null}>
                      {t('me.subscription.continueCheckout')}
                    </Button>
                    <Button
                      variant="tonal"
                      onClick={() => setConfirm({ kind: 'cancel_checkout' })}
                      loading={busyAction === 'cancel-checkout'}
                      disabled={busyAction !== null && busyAction !== 'cancel-checkout'}
                    >
                      {t('me.subscription.action.cancelCheckout')}
                    </Button>
                  </>
                ) : null}
                {live ? (
                  cancelScheduled ? (
                    <Button
                      variant="tonal"
                      onClick={() => void handleResume()}
                      loading={busyAction === 'resume'}
                      disabled={busyAction !== null && busyAction !== 'resume'}
                    >
                      {t('me.subscription.action.resume')}
                    </Button>
                  ) : (
                    <Button
                      variant="tonal"
                      onClick={() => setConfirm({ kind: 'cancel' })}
                      disabled={busyAction !== null}
                    >
                      {t('me.subscription.action.cancel')}
                    </Button>
                  )
                ) : null}
                {!pending ? (
                  <Button
                    variant="tonal"
                    onClick={() => void handlePortal()}
                    loading={busyAction === 'portal'}
                    disabled={busyAction !== null && busyAction !== 'portal'}
                  >
                    {t('me.subscription.action.manageBilling')}
                  </Button>
                ) : null}
              </div>
            ) : null}
          </Card>

          <Card
            className="subscription-usage-card"
            variant="surface"
            ariaLabel={t('me.subscription.usageTitle')}
          >
            <h2>{t('me.subscription.usageTitle')}</h2>
            <div className="subscription-usage-grid">
              <div className="subscription-usage-item">
                <span>{t('me.subscription.usageAgents')}</span>
                <strong>
                  {t('me.subscription.usageValue', {
                    used: overview.usage.agents.used,
                    limit: overview.usage.agents.limit,
                  })}
                </strong>
              </div>
              <div className="subscription-usage-item">
                <span>{t('me.subscription.usageMailboxes')}</span>
                <strong>
                  {t('me.subscription.usageValue', {
                    used: overview.usage.mailboxes.used,
                    limit: overview.usage.mailboxes.service_capacity,
                  })}
                </strong>
                {overview.usage.mailboxes.plan_seats > 0 ? (
                  <small>
                    {t('me.subscription.usageMailboxPlan', { seats: overview.usage.mailboxes.plan_seats })}
                  </small>
                ) : null}
              </div>
            </div>
            <p className="subscription-usage-note">{t('me.subscription.usageNote')}</p>
          </Card>
        </>
      ) : null}

      <section className="subscription-plans-section" aria-labelledby="subscription-plans-heading">
        <header className="subscription-section-header">
          <h2 id="subscription-plans-heading">{t('me.subscription.plansTitle')}</h2>
          <p>{t('me.subscription.plansNote')}</p>
        </header>
        {catalog ? (
          <div className="subscription-plan-grid">
            {catalog.plans.map((plan) => {
              const state = planAction(plan);
              const busyKey =
                state.action === 'subscribe'
                  ? 'checkout:' + plan.code
                  : state.action === 'upgrade' || state.action === 'downgrade'
                    ? state.action + ':' + plan.code
                    : '';
              return (
                <Card
                  key={plan.code}
                  className="subscription-plan-card"
                  variant="surface"
                  ariaLabel={plan.name}
                >
                  <header className="subscription-plan-head">
                    <h3>{plan.name}</h3>
                    <p className="subscription-plan-price">
                      <strong>${plan.price_usd}</strong> <span>{t('me.subscription.perMonth')}</span>
                    </p>
                  </header>
                  <p className="subscription-plan-quota">
                    {t('me.subscription.planQuota', {
                      agents: plan.agents,
                      mailboxes: plan.mailboxes,
                    })}
                  </p>
                  <p className="subscription-plan-note">{t('me.subscription.planEntitlementNote')}</p>
                  <Button
                    variant={state.action === 'subscribe' || state.action === 'upgrade' ? 'filled' : 'tonal'}
                    className="subscription-plan-action"
                    disabled={state.disabled || (busyAction !== null && busyKey !== busyAction)}
                    loading={busyAction !== null && busyKey === busyAction}
                    onClick={() => handlePlanClick(plan)}
                  >
                    {state.label}
                  </Button>
                </Card>
              );
            })}
          </div>
        ) : catalogState === 'loading' ? (
          <p className="subscription-loading" role="status">
            {t('me.subscription.loading')}
          </p>
        ) : (
          <ErrorState
            title={t('me.subscription.loadFailed')}
            retryLabel={t('me.subscription.retry')}
            onRetry={() => {
              setActionError('');
              void loadCatalog();
            }}
          />
        )}
      </section>

      <ConfirmDialog
        open={confirm !== null}
        title={confirmTitle}
        description={confirmDescription}
        confirmLabel={confirmLabel}
        cancelLabel={t('common.action.cancel')}
        closeLabel={t('common.action.cancel')}
        busy={busyAction !== null}
        destructive={confirm?.kind === 'cancel'}
        onConfirm={() => {
          void handleConfirm();
        }}
        onClose={() => {
          if (busyAction === null) {
            setConfirm(null);
          }
        }}
      />
    </div>
  );
}
