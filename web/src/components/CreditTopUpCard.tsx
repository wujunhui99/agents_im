import { useEffect, useRef, useState } from 'react';
import { CreditCard, LoaderCircle } from 'lucide-react';
import type { UserProfile } from '../api/user';
import { createCreditCheckout } from '../api/payments';
import { fetchFeatureFlags } from '../api/features';
import { Card } from './ui/Card';
import { Button } from './ui/Button';
import { useI18n } from '../i18n';

type CreditTopUpCardProps = {
  profile: UserProfile;
};

export function CreditTopUpCard({ profile }: CreditTopUpCardProps) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const checkoutPromise = useRef<Promise<Awaited<ReturnType<typeof createCreditCheckout>>> | null>(null);

  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => { if (!cancelled) setEnabled(flags.payments_enabled); })
      .catch(() => { if (!cancelled) setEnabled(false); });
    return () => { cancelled = true; };
  }, []);

  async function prepareCheckout() {
    if (checkoutPromise.current) {
      const cached = await checkoutPromise.current;
      const expiresAt = cached.expires_at ? Date.parse(cached.expires_at) : Number.NaN;
      if (!Number.isFinite(expiresAt) || expiresAt > Date.now() + 30_000) {
        return cached;
      }
      checkoutPromise.current = null;
    }
    checkoutPromise.current = createCreditCheckout({
      buyer_identity: profile.user_id,
      buyer_email: profile.email,
      credit_amount: '10',
      environment: window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod',
    }).catch((error) => {
      checkoutPromise.current = null;
      throw error;
    });
    return checkoutPromise.current;
  }

  useEffect(() => {
    if (!enabled) return;
    // Warm the Waffo checkout session while the user is looking at the card.
    // The click then only has to navigate, instead of waiting for a remote API.
    void prepareCheckout().catch(() => {});
  }, [enabled, profile.user_id, profile.email]);

  if (!enabled) return null;

  async function handleTopUp() {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const result = await prepareCheckout();
      window.location.href = result.checkout_url;
    } catch {
      setError(t('me.credit.error'));
      setBusy(false);
    }
  }

  return (
    <Card className="me-credit-card">
      <div className="me-credit-main">
        <span className="me-credit-icon" aria-hidden>
          <CreditCard size={22} strokeWidth={2.1} />
        </span>
        <div className="me-credit-copy">
          <div className="me-credit-heading">
            <strong className="me-credit-title">{t('me.credit.title')}</strong>
            <span className="me-credit-badge">{t('me.credit.badge')}</span>
          </div>
          <p className="me-credit-helper">{t('me.credit.helper')}</p>
          {error ? <p className="form-error" role="alert">{error}</p> : null}
        </div>
        <Button
          variant="tonal"
          size="small"
          className="me-credit-action"
          onClick={handleTopUp}
          disabled={busy}
          aria-busy={busy}
          aria-label={t('me.credit.aria')}
        >
          {busy ? <LoaderCircle className="me-credit-spinner" size={16} aria-hidden /> : <CreditCard size={16} aria-hidden />}
          <span>{busy ? t('me.credit.opening') : t('me.credit.action')}</span>
        </Button>
      </div>
    </Card>
  );
}
