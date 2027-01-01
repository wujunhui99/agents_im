import { Bot, Plug, RefreshCw } from 'lucide-react';
import { useI18n } from '../i18n';
import { Link } from '../router';

export const EMPTY_AGENT_COPY_KEY = 'emptyAgent.copy' as const;

export function EmptyAgentState({
  onRefresh,
  refreshing = false,
}: {
  onRefresh: () => void;
  refreshing?: boolean;
}) {
  const { t } = useI18n();
  return (
    <section className="empty-agent" aria-labelledby="empty-agent-title">
      <div className="empty-agent__art" aria-hidden="true">
        <span className="empty-agent__ring empty-agent__ring--outer" />
        <span className="empty-agent__ring empty-agent__ring--inner" />
        <span className="empty-agent__icon">
          <Bot size={28} />
        </span>
      </div>
      <p className="eyebrow">NO AGENT PAIRED</p>
      <h2 id="empty-agent-title">{t('emptyAgent.title')}</h2>
      <p className="empty-agent__copy">{t('emptyAgent.copy')}</p>
      <div className="empty-agent__actions">
        <Link to="/integrations" className="btn btn--secondary">
          <Plug size={15} aria-hidden="true" />
          {t('emptyAgent.viewSetup')}
        </Link>
        <button
          type="button"
          className="btn btn--primary"
          onClick={onRefresh}
          disabled={refreshing}
        >
          {refreshing ? (
            <span className="spinner" aria-hidden="true" />
          ) : (
            <RefreshCw size={15} aria-hidden="true" />
          )}
          {refreshing ? t('common.refreshing') : t('common.refresh')}
        </button>
      </div>
      <p className="empty-agent__foot">{t('emptyAgent.foot')}</p>
    </section>
  );
}
