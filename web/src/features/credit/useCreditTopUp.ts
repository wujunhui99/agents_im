import { useCallback, useEffect, useRef, useState } from 'react';
import { createCreditCheckout } from '../../api/payments';
import type { UserProfile } from '../../api/user';
import { useI18n } from '../../i18n';

export type CreditTopUpController = {
  busy: boolean;
  error: string;
  topUp: () => Promise<void>;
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

/**
 * Owns checkout creation and retry state for the Credit card.
 *
 * There is deliberately no cached checkout promise: a Waffo session is
 * single-use, so a failed or cancelled attempt must never be replayed. Every
 * click creates a fresh session, which is what makes "retry after failure" and
 * "return from Waffo and retry" work.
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

  const topUp = useCallback(async () => {
    if (busyRef.current) {
      return;
    }
    busyRef.current = true;
    setBusy(true);
    setError('');
    try {
      const result = await createCreditCheckout({
        buyer_identity: profile.user_id,
        buyer_email: profile.email,
        credit_amount: '10',
        environment: window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod',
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
