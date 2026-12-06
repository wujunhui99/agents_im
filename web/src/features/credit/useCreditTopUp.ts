import { useCallback, useEffect, useRef, useState } from 'react';
import { createCreditCheckout, createSubscriptionCheckout } from '../../api/payments';
import type { UserProfile } from '../../api/user';
import { useI18n } from '../../i18n';
import {
  isTopUpSelection,
  subscriptionPlanById,
  type CreditTopUpSelection,
} from './creditPlans';
import { parseTopUpAmount } from './topUpAmount';

export type CreditTopUpController = {
  busy: boolean;
  error: string;
  /** Starts a hosted checkout for the selected amount or subscription plan. */
  topUp: (selection: CreditTopUpSelection) => Promise<void>;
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
};

export function paymentEnvironment(): 'uat' | 'prod' {
  return window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod';
}

/**
 * Owns checkout creation and retry state for the Credit card.
 *
 * Every attempt creates a fresh session: a custom amount cannot be warmed
 * ahead of time, and subscriptions must not reuse a previous session either.
 *
 * Retry is deliberately a new call, not a replay: a failed selection leaves
 * the picker open and the next click creates a new session.
 */
export function useCreditTopUp({ profile, launchCheckout }: UseCreditTopUpOptions): CreditTopUpController {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const busyRef = useRef(false);

  const launch =
    launchCheckout ??
    ((checkoutUrl: string) => {
      window.location.assign(checkoutUrl);
    });

  const reset = useCallback(() => {
    busyRef.current = false;
    setBusy(false);
    setError('');
  }, []);

  const topUp = useCallback(async (selection: CreditTopUpSelection) => {
    if (busyRef.current) {
      return;
    }
    // The card validates before calling, but the hook stays safe on its own.
    const isTopUp = isTopUpSelection(selection);
    let amountUsd = '';
    if (isTopUp) {
      const parsed = parseTopUpAmount(selection.amountUsd);
      if (!parsed.ok) {
        setError(t('me.credit.plan.amountInvalid'));
        return;
      }
      amountUsd = parsed.value.amountUsd;
    } else {
      subscriptionPlanById(selection.plan);
    }

    busyRef.current = true;
    setBusy(true);
    setError('');
    try {
      const result = isTopUp
        ? await createCreditCheckout({
            buyer_identity: profile.user_id,
            buyer_email: profile.email,
            amount_usd: amountUsd,
            environment: paymentEnvironment(),
          })
        : await createSubscriptionCheckout({
            buyer_identity: profile.user_id,
            buyer_email: profile.email,
            plan: selection.plan,
            environment: paymentEnvironment(),
          });
      launch(result.checkout_url);
    } catch {
      setError(t('me.credit.error'));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }, [launch, profile.email, profile.user_id, t]);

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
    }

    window.addEventListener('pageshow', handlePageShow);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      window.removeEventListener('pageshow', handlePageShow);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [reset]);

  return { busy, error, topUp, reset };
}
