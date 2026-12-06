import { useEffect, useState } from 'react';
import { CreditCard } from 'lucide-react';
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

  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => { if (!cancelled) setEnabled(flags.payments_enabled); })
      .catch(() => { if (!cancelled) setEnabled(false); });
    return () => { cancelled = true; };
  }, []);

  if (!enabled) return null;

  async function handleTopUp() {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const result = await createCreditCheckout({
        buyer_identity: profile.user_id,
        buyer_email: profile.email,
        credit_amount: '10',
        environment: window.location.hostname === 'uat.agtim.xyz' ? 'uat' : 'prod',
      });
      window.location.href = result.checkout_url;
    } catch {
      setError(t('me.credit.error'));
      setBusy(false);
    }
  }

  return (
    <Card className="me-credit-card">
      <div className="me-credit-row">
        <div>
          <strong>{t('me.credit.title')}</strong>
          <p className="me-language-helper">{t('me.credit.helper')}</p>
          {error ? <p className="form-error" role="alert">{error}</p> : null}
        </div>
        <Button variant="tonal" size="small" onClick={handleTopUp} disabled={busy} aria-label={t('me.credit.aria')}>
          <CreditCard size={16} aria-hidden />
          <span>{busy ? t('me.credit.opening') : t('me.credit.action')}</span>
        </Button>
      </div>
    </Card>
  );
}
