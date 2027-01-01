import { TriangleAlert } from 'lucide-react';
import type { MailQuota } from '../api/mail';
import { useI18n } from '../i18n';

export function QuotaPanel({ quota }: { quota: MailQuota }) {
  const { t } = useI18n();
  const base = Math.max(0, Number(quota.base_quantity) || 0);
  const purchased = Math.max(0, Number(quota.purchased_quantity) || 0);
  const used = Math.max(0, Number(quota.used_quantity) || 0);
  const available = Math.max(0, Number(quota.available_quantity) || 0);
  const total = base + purchased;
  const usedPercent = total > 0 ? Math.min(100, (used / total) * 100) : 0;
  const basePercent = total > 0 ? (base / total) * 100 : 0;
  const purchasedPercent = total > 0 ? (purchased / total) * 100 : 0;
  const overQuota = Boolean(quota.over_quota) || used > total;

  return (
    <aside className="quota-panel" aria-label={t('quota.aria')}>
      <div className="quota-panel__head">
        <div>
          <p className="quota-panel__eyebrow mono">MAILBOX QUOTA</p>
          <p className="quota-panel__available">
            <span data-testid="quota-available-big">{available}</span>
            <small>{t('quota.availableSuffix')}</small>
          </p>
        </div>
        <span className="quota-panel__total mono">
          {t('quota.total', { total })}
        </span>
      </div>

      <div className="quota-panel__block">
        <div className="quota-panel__block-head">
          <span>{t('quota.usage')}</span>
          <span className="mono">
            {used} / {total}
          </span>
        </div>
        <div
          className="quota-bar"
          role="progressbar"
          aria-label={t('quota.progressAria')}
          aria-valuemin={0}
          aria-valuemax={Math.max(total, 1)}
          aria-valuenow={Math.min(used, Math.max(total, 1))}
        >
          <span className="quota-bar__used" style={{ width: `${usedPercent}%` }} />
        </div>
      </div>

      <div className="quota-panel__block">
        <div className="quota-panel__block-head">
          <span>{t('quota.composition')}</span>
          <span className="mono">free + purchased</span>
        </div>
        <div className="quota-bar quota-bar--composition" aria-hidden="true">
          {total > 0 ? (
            <>
              <span className="quota-bar__free" style={{ width: `${basePercent}%` }} />
              <span className="quota-bar__purchased" style={{ width: `${purchasedPercent}%` }} />
            </>
          ) : null}
        </div>
        <div className="quota-panel__legend">
          <span>
            <i className="legend-dot legend-dot--free" aria-hidden="true" />
            {t('quota.free')} <strong className="mono" data-testid="quota-free">{base}</strong>
          </span>
          <span>
            <i className="legend-dot legend-dot--purchased" aria-hidden="true" />
            {t('quota.purchased')} <strong className="mono" data-testid="quota-purchased">{purchased}</strong>
          </span>
        </div>
        <p className="quota-panel__hint">{t('quota.hint')}</p>
      </div>

      <dl className="quota-stats">
        <div>
          <dt>{t('quota.used')}</dt>
          <dd className="mono" data-testid="quota-used">{used}</dd>
        </div>
        <div>
          <dt>{t('quota.available')}</dt>
          <dd className="mono" data-testid="quota-available">{available}</dd>
        </div>
      </dl>

      {overQuota ? (
        <p className="quota-panel__warning" role="alert">
          <TriangleAlert size={15} aria-hidden="true" />
          {t('quota.overQuota')}
        </p>
      ) : null}
    </aside>
  );
}
