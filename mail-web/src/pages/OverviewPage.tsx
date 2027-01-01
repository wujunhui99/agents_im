import { ArrowRight, ArrowUpRight, CircleAlert, CreditCard, Mail } from 'lucide-react';
import { useCallback, useState } from 'react';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { EmptyAgentState } from '../components/EmptyAgentState';
import { InboxDrawer } from '../components/InboxDrawer';
import { MailboxCard } from '../components/MailboxCard';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { QuotaPanel } from '../components/QuotaPanel';
import { useI18n } from '../i18n';
import { Link } from '../router';
import type { Mailbox } from '../api/mail';
import { describeGenericError } from '../utils/errors';

export function OverviewPage() {
  const { api } = useAuth();
  const { agent, mailboxes, quota, loading, refreshing, error, refresh } = useMailData();
  const { t, locale } = useI18n();
  const [inboxMailbox, setInboxMailbox] = useState<Mailbox | null>(null);
  const closeInbox = useCallback(() => setInboxMailbox(null), []);

  if (loading) {
    return <OverviewSkeleton />;
  }
  if (error && !agent) {
    return (
      <>
        <PageHead
          eyebrow="OVERVIEW"
          title={t('overview.title')}
          description={t('overview.description')}
        />
        <PageError
          message={describeGenericError(error, t('overview.error.load'), locale)}
          onRetry={() => {
            void refresh();
          }}
          retrying={refreshing}
        />
      </>
    );
  }
  if (!agent) {
    return (
      <>
        <PageHead
          eyebrow="OVERVIEW"
          title={t('overview.title')}
          description={t('overview.description')}
        />
        <EmptyAgentState
          onRefresh={() => {
            void refresh();
          }}
          refreshing={refreshing}
        />
      </>
    );
  }

  return (
    <>
      <PageHead
        eyebrow="OVERVIEW"
        title={t('overview.title')}
        description={t('overview.description')}
      />

      {error ? (
        <div className="alert alert--error page-alert" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {t('overview.error.refresh', {
              message: describeGenericError(error, undefined, locale),
            })}
          </span>
          <button
            type="button"
            className="text-link text-link--inline"
            onClick={() => {
              void refresh();
            }}
          >
            {t('common.retry')}
          </button>
        </div>
      ) : null}

      <section className="overview-hero" aria-labelledby="overview-title">
        <div className="overview-hero__copy">
          <p className="eyebrow eyebrow--inverted">
            {agent.display_name ? `${agent.display_name} · AGENT MAIL` : 'AGENT MAIL'}
          </p>
          <h1 id="overview-title">
            {t('overview.hero.titleLine1')}
            <br />
            {t('overview.hero.titleLine2')}
          </h1>
          {locale === 'zh-CN' ? (
            <p className="overview-hero__en mono">Every agent gets a real inbox.</p>
          ) : null}
          <p className="overview-hero__lead">{t('overview.hero.lead')}</p>
          <div className="overview-hero__actions">
            <Link to="/mailboxes" className="btn btn--light btn--lg">
              {t('overview.hero.claim')}
              <ArrowUpRight size={16} aria-hidden="true" />
            </Link>
            <Link to="/billing" className="btn btn--outline-light btn--lg">
              {t('overview.hero.buyMore')}
              <CreditCard size={16} aria-hidden="true" />
            </Link>
          </div>
        </div>
        {quota ? (
          <QuotaPanel quota={quota} />
        ) : (
          <aside className="quota-panel quota-panel--empty" aria-label={t('quota.aria')}>
            <p className="quota-panel__eyebrow mono">MAILBOX QUOTA</p>
            <p>{t('overview.quota.loading')}</p>
          </aside>
        )}
      </section>

      <section aria-labelledby="overview-mailboxes-title">
        <div className="section-head">
          <div>
            <p className="eyebrow">MAILBOXES</p>
            <h2 id="overview-mailboxes-title">
              {t('overview.mailboxes.title')}{' '}
              <span className="section-head__count mono">{mailboxes.length}</span>
            </h2>
          </div>
          <Link to="/mailboxes" className="text-link">
            {t('overview.mailboxes.manageAll')}
            <ArrowRight size={14} aria-hidden="true" />
          </Link>
        </div>
        {mailboxes.length === 0 ? (
          <div className="empty-panel">
            <span className="empty-panel__icon" aria-hidden="true">
              <Mail size={22} />
            </span>
            <h3>{t('overview.mailboxes.emptyTitle')}</h3>
            <p>{t('overview.mailboxes.emptyCopy')}</p>
            <Link to="/mailboxes" className="btn btn--primary btn--sm">
              {t('overview.mailboxes.claim')}
              <ArrowUpRight size={14} aria-hidden="true" />
            </Link>
          </div>
        ) : (
          <div className="mailbox-grid">
            {mailboxes.map((mailbox) => (
              <MailboxCard key={mailbox.id} mailbox={mailbox} onOpen={setInboxMailbox} />
            ))}
          </div>
        )}
      </section>

      {inboxMailbox ? (
        <InboxDrawer
          agent={agent}
          mailbox={inboxMailbox}
          api={api.mail}
          onClose={closeInbox}
        />
      ) : null}
    </>
  );
}

function OverviewSkeleton() {
  const { t } = useI18n();
  return (
    <div className="page-skeleton" role="status" aria-label={t('overview.loadingAria')}>
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="skeleton skeleton--hero" />
      <div className="mailbox-grid">
        <span className="skeleton skeleton--card" />
        <span className="skeleton skeleton--card" />
      </div>
      <span className="sr-only">{t('common.loading')}</span>
    </div>
  );
}
