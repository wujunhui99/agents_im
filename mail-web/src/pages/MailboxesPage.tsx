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
import { describeGenericError } from '../utils/errors';

export function MailboxesPage() {
  const { api } = useAuth();
  const { agent, mailboxes, quota, loading, refreshing, error, refresh, applyClaim } = useMailData();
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
          title="邮箱"
          description="领取新的收件地址，并打开发件箱查看已经送达的邮件。"
        />
        <PageError
          message={describeGenericError(error, '无法加载 Agent 与邮箱信息，请稍后重试。')}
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
          title="邮箱"
          description="领取新的收件地址，并打开发件箱查看已经送达的邮件。"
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
        title="邮箱"
        description="领取新的收件地址，并打开发件箱查看已经送达的邮件。"
      />

      {error ? (
        <div className="alert alert--error page-alert" role="alert">
          <CircleAlert size={16} aria-hidden="true" />
          <span>刷新数据时遇到问题：{describeGenericError(error)}</span>
          <button
            type="button"
            className="text-link text-link--inline"
            onClick={() => {
              void refresh();
            }}
          >
            重试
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
                全部邮箱 <span className="section-head__count mono">{mailboxes.length}</span>
              </h2>
            </div>
          </div>
          {mailboxes.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Mail size={22} />
              </span>
              <h3>还没有邮箱</h3>
              <p>在左侧输入前缀，领取这个 Agent 的第一个邮箱。</p>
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
  return (
    <div className="page-skeleton" role="status" aria-label="正在加载邮箱">
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="claim-layout">
        <span className="skeleton skeleton--card skeleton--tall" />
        <span className="skeleton skeleton--card" />
      </div>
      <span className="sr-only">正在加载…</span>
    </div>
  );
}
