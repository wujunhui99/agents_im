import { useCallback, useEffect, useRef, useState } from 'react';
import { createCreditCheckout, createSubscriptionCheckout } from '../../api/payments';
import type { UserProfile } from '../../api/user';
import { useI18n } from '../../i18n';
import { creditPlanById, type CreditPlanId } from './creditPlans';

export type CreditTopUpController = {
  busy: boolean;
  error: string;
  topUp: (plan?: CreditPlanId) => Promise<void>;
  prefetch: () => void;
  reset: () => void;
};

type UseCreditTopUpOptions = {
  profile: UserProfile;
  /**
   * Where to send the buyer after a checkout session is created. This is the
   * seam for a future embedded checkout (Waffo Pay / Stripe): the card only
   * owns the button, not the payment surface. The default keeps the existing
   * Pancake hosted checkout working with a same-tab redirect.
   */
  launchCheckout?: (checkoutUrl: string) => void;
  /** Warm a session once the authenticated app mounts (UAT only for now). */
  prefetchOnMount?: boolean;
};

export function paymentEnvironment(): 'uat' | 'prod' {
  return window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod';
}

/**
 * Owns checkout creation and retry state for the Credit card.
 *
 * Direct top-ups still reuse a warm checkout session when one is available.
 * Subscriptions never do: each plan selection is a fresh authenticated Waffo
 * session, so a failed or cancelled attempt can be retried with a clean one.
 *
 * Retry is deliberately a new call, not a replay: a failed selection leaves
 * the picker open and the next click creates a new session.
 */
export function useCreditTopUp({ profile, launchCheckout, prefetchOnMount = false }: UseCreditTopUpOptions): CreditTopUpController {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const busyRef = useRef(false);
  const checkoutRef = useRef<{ promise: Promise<Awaited<ReturnType<typeof createCreditCheckout>>>; expiresAt: number } | null>(null);

  const launch =
    launchCheckout ??
    ((checkoutUrl: string) => {
      window.location.assign(checkoutUrl);
    });

  const reset = useCallback(() => {
    busyRef.current = false;
    checkoutRef.current = null;
    setBusy(false);
    setError('');
  }, []);

  // Direct top-up: 100 points = $1, sent to the top-up endpoint as points.
  const createTopUpCheckout = useCallback(() => {
    const now = Date.now();
    if (checkoutRef.current && checkoutRef.current.expiresAt > now + 10 * 60_000) {
      return checkoutRef.current.promise;
    }

    const promise = createCreditCheckout({
      buyer_identity: profile.user_id,
      buyer_email: profile.email,
      credit_amount: '100',
      environment: paymentEnvironment(),
    }).then((result) => {
      const providerExpiry = result.expires_at ? Date.parse(result.expires_at) : now + 2 * 60 * 60_000;
      // Keep our reusable snapshot below both the provider TTL and our 90m cap.
      const expiresAt = Math.min(providerExpiry, now + 90 * 60_000);
      checkoutRef.current = { promise, expiresAt };
      return result;
    }).catch((error) => {
      if (checkoutRef.current?.promise === promise) {
        checkoutRef.current = null;
      }
      throw error;
    });

    // Reserve the single-flight slot immediately; the TTL is corrected on resolve.
    checkoutRef.current = { promise, expiresAt: now + 90 * 60_000 };
    return promise;
  }, [profile.email, profile.user_id]);

  const prefetch = useCallback(() => {
    if (busyRef.current) {
      return;
    }
    void createTopUpCheckout().catch(() => {
      // A prefetch is opportunistic; the click path retries with a fresh session.
    });
  }, [createTopUpCheckout]);

  useEffect(() => {
    if (prefetchOnMount) {
      prefetch();
    }
  }, [prefetch, prefetchOnMount]);

  const topUp = useCallback(async (planId: CreditPlanId = 'topup') => {
    if (busyRef.current) {
      return;
    }
    const plan = creditPlanById(planId);
    busyRef.current = true;
    setBusy(true);
    setError('');
    try {
      const result = plan.kind === 'subscription'
        ? await createSubscriptionCheckout({
            buyer_identity: profile.user_id,
            buyer_email: profile.email,
            plan: plan.id,
            environment: paymentEnvironment(),
          })
        : await createTopUpCheckout();
      // The session is single-use from here on; never replay this URL.
      checkoutRef.current = null;
      launch(result.checkout_url);
    } catch {
      setError(t('me.credit.error'));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }, [createTopUpCheckout, launch, profile.email, profile.user_id, t]);

  // A bfcache restore or a return from the Waffo tab means the previous attempt
  // is over; clear the busy/error state so the button can be used again.
  useEffect(() => {
    let hidden = false;

    function handlePageShow(event: PageTransitionEvent) {
      if (event.persisted) {
        reset();
      }
    }

    function handleVisibilityChange() {
      if (document.visibilityState === 'hidden') {
        hidden = true;
        return;
      }
      if (hidden) {
        hidden = false;
        reset();
      }
      // Return to the tab with a nearly expired snapshot: refresh it quietly.
      prefetch();
    }

    window.addEventListener('pageshow', handlePageShow);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      window.removeEventListener('pageshow', handlePageShow);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [prefetch, reset]);

  return { busy, error, topUp, prefetch, reset };
}
