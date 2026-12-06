import { useCallback, useEffect, useRef, useState } from 'react';
import { createCreditCheckout } from '../../api/payments';
import type { UserProfile } from '../../api/user';
import { useI18n } from '../../i18n';

export type CreditTopUpController = {
  busy: boolean;
  error: string;
  topUp: () => Promise<void>;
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

/**
 * Owns checkout creation and retry state for the Credit card.
 *
 * There is deliberately no cached checkout promise: a Waffo session is
 * single-use, so a failed or cancelled attempt must never be replayed. Every
 * click creates a fresh session, which is what makes "retry after failure" and
 * "return from Waffo and retry" work.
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

  const createCheckout = useCallback(() => {
    const now = Date.now();
    if (checkoutRef.current && checkoutRef.current.expiresAt > now + 10 * 60_000) {
      return checkoutRef.current.promise;
    }

    const promise = createCreditCheckout({
      buyer_identity: profile.user_id,
      buyer_email: profile.email,
      credit_amount: '10',
      environment: window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod',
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
    void createCheckout().catch(() => {
      // A prefetch is opportunistic; the click path retries with a fresh session.
    });
  }, [createCheckout]);

  useEffect(() => {
    if (prefetchOnMount) {
      prefetch();
    }
  }, [prefetch, prefetchOnMount]);

  const topUp = useCallback(async () => {
    if (busyRef.current) {
      return;
    }
    busyRef.current = true;
    setBusy(true);
    setError('');
    try {
      const result = await createCheckout();
      // The session is single-use from here on; never replay this URL.
      checkoutRef.current = null;
      launch(result.checkout_url);
    } catch {
      setError(t('me.credit.error'));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }, [createCheckout, launch, t]);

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
