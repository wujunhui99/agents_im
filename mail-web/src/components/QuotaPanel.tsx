import { TriangleAlert } from 'lucide-react';
import type { MailQuota } from '../api/mail';

export function QuotaPanel({ quota }: { quota: MailQuota }) {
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
    <aside className="quota-panel" aria-label="邮箱额度">
      <div className="quota-panel__head">
        <div>
          <p className="quota-panel__eyebrow mono">MAILBOX QUOTA</p>
          <p className="quota-panel__available">
            <span data-testid="quota-available-big">{available}</span>
            <small>个可用</small>
          </p>
        </div>
        <span className="quota-panel__total mono">
          共 {total} 个
        </span>
      </div>

      <div className="quota-panel__block">
        <div className="quota-panel__block-head">
          <span>使用进度</span>
          <span className="mono">
            {used} / {total}
          </span>
        </div>
        <div
          className="quota-bar"
          role="progressbar"
          aria-label="邮箱额度使用进度"
          aria-valuemin={0}
          aria-valuemax={Math.max(total, 1)}
          aria-valuenow={Math.min(used, Math.max(total, 1))}
        >
          <span className="quota-bar__used" style={{ width: `${usedPercent}%` }} />
        </div>
      </div>

      <div className="quota-panel__block">
        <div className="quota-panel__block-head">
          <span>额度构成</span>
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
            免费额度 <strong className="mono" data-testid="quota-free">{base}</strong>
          </span>
          <span>
            <i className="legend-dot legend-dot--purchased" aria-hidden="true" />
            已购买 <strong className="mono" data-testid="quota-purchased">{purchased}</strong>
          </span>
        </div>
        <p className="quota-panel__hint">
          免费额度按账号共享：每个免费账号最多 3 个免费邮箱，每个 Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个；@agtim.io 与超额邮箱使用已购买容量。
        </p>
      </div>

      <dl className="quota-stats">
        <div>
          <dt>已用</dt>
          <dd className="mono" data-testid="quota-used">{used}</dd>
        </div>
        <div>
          <dt>可用</dt>
          <dd className="mono" data-testid="quota-available">{available}</dd>
        </div>
      </dl>

      {overQuota ? (
        <p className="quota-panel__warning" role="alert">
          <TriangleAlert size={15} aria-hidden="true" />
          当前已超出可用额度，请购买更多额度或清理不再使用的邮箱。
        </p>
      ) : null}
    </aside>
  );
}
