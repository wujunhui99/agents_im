import { CircleAlert, Mail } from 'lucide-react';
import { useCallback, useState } from 'react';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import type { Mailbox } from '../api/mail';
import { ClaimMailboxForm } from '../components/ClaimMailboxForm';
import { EmptyAgentState } from '../components/EmptyAgentState';
import { InboxDrawer } from '../components/InboxDrawer';
import { MailboxCard } from '../components/MailboxCard';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { useI18n } from '../i18n';
import { describeGenericError } from '../utils/errors';

export function MailboxesPage() {
  const { api } = useAuth();
  const { agent, mailboxes, quota, loading, refreshing, error, refresh, applyClaim } = useMailData();
  const { t, locale } = useI18n();
  const [inboxMailbox, setInboxMailbox] = useState<Mailbox | null>(null);
  const closeInbox = useCallback(() => setInboxMailbox(null), []);

  if (loading) {
    return <MailboxesSkeleton />;
  }
  if (error && !agent) {
    return (
      <>
        <PageHead
          eyebrow="MAILBOXES"
          title={t('mailboxes.title')}
          description={t('mailboxes.description')}
        />
        <PageError
          message={describeGenericError(error, t('mailboxes.error.load'), locale)}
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
          eyebrow="MAILBOXES"
          title={t('mailboxes.title')}
          description={t('mailboxes.description')}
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
        eyebrow="MAILBOXES"
        title={t('mailboxes.title')}
        description={t('mailboxes.description')}
      />

      {error ? (
        <div className="alert alert--error page-alert" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>
            {t('mailboxes.error.refresh', {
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

      <div className="claim-layout">
        <ClaimMailboxForm
          agent={agent}
          api={api.mail}
          quota={quota}
          onClaimed={applyClaim}
          onRefresh={refresh}
        />

        <section aria-labelledby="mailboxes-list-title">
          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">ALL MAILBOXES</p>
              <h2 id="mailboxes-list-title">
                {t('mailboxes.allTitle')}{' '}
                <span className="section-head__count mono">{mailboxes.length}</span>
              </h2>
            </div>
          </div>
          {mailboxes.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Mail size={22} />
              </span>
              <h3>{t('mailboxes.emptyTitle')}</h3>
              <p>{t('mailboxes.emptyCopy')}</p>
            </div>
          ) : (
            <div className="mailbox-list">
              {mailboxes.map((mailbox) => (
                <MailboxCard
                  key={mailbox.id}
                  mailbox={mailbox}
                  variant="row"
                  onOpen={setInboxMailbox}
                />
              ))}
            </div>
          )}
        </section>
      </div>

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

function MailboxesSkeleton() {
  const { t } = useI18n();
  return (
    <div className="page-skeleton" role="status" aria-label={t('mailboxes.loadingAria')}>
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="claim-layout">
        <span className="skeleton skeleton--card skeleton--tall" />
        <span className="skeleton skeleton--card" />
      </div>
      <span className="sr-only">{t('common.loading')}</span>
    </div>
  );
}
