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
import { Link } from '../router';
import type { Mailbox } from '../api/mail';
import { describeGenericError } from '../utils/errors';

export function OverviewPage() {
  const { api } = useAuth();
  const { agent, mailboxes, quota, loading, refreshing, error, refresh } = useMailData();
  const [inboxMailbox, setInboxMailbox] = useState<Mailbox | null>(null);
  const closeInbox = useCallback(() => setInboxMailbox(null), []);

  if (loading) {
    return <OverviewSkeleton />;
  }
  if (error && !agent) {
    return (
      <>
        <PageHead eyebrow="OVERVIEW" title="总览" description="你的 Agent 邮箱、额度与收件入口，一页掌握。" />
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
        <PageHead eyebrow="OVERVIEW" title="总览" description="你的 Agent 邮箱、额度与收件入口，一页掌握。" />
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
        title="总览"
        description="你的 Agent 邮箱、额度与收件入口，一页掌握。"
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

      <section className="overview-hero" aria-labelledby="overview-title">
        <div className="overview-hero__copy">
          <p className="eyebrow eyebrow--inverted">
            {agent.display_name ? `${agent.display_name} · AGENT MAIL` : 'AGENT MAIL'}
          </p>
          <h1 id="overview-title">
            每个 Agent，
            <br />
            都该有一个真正的收件箱。
          </h1>
          <p className="overview-hero__en mono">Every agent gets a real inbox.</p>
          <p className="overview-hero__lead">
            为你的 Agent 领取专属地址、查看额度，并通过 MCP 或 API 让它自己收发邮件。
          </p>
          <div className="overview-hero__actions">
            <Link to="/mailboxes" className="btn btn--light btn--lg">
              领取邮箱
              <ArrowUpRight size={16} aria-hidden="true" />
            </Link>
            <Link to="/billing" className="btn btn--outline-light btn--lg">
              购买更多
              <CreditCard size={16} aria-hidden="true" />
            </Link>
          </div>
        </div>
        {quota ? (
          <QuotaPanel quota={quota} />
        ) : (
          <aside className="quota-panel quota-panel--empty" aria-label="邮箱额度">
            <p className="quota-panel__eyebrow mono">MAILBOX QUOTA</p>
            <p>正在读取额度…</p>
          </aside>
        )}
      </section>

      <section aria-labelledby="overview-mailboxes-title">
        <div className="section-head">
          <div>
            <p className="eyebrow">MAILBOXES</p>
            <h2 id="overview-mailboxes-title">
              邮箱 <span className="section-head__count mono">{mailboxes.length}</span>
            </h2>
          </div>
          <Link to="/mailboxes" className="text-link">
            管理全部
            <ArrowRight size={14} aria-hidden="true" />
          </Link>
        </div>
        {mailboxes.length === 0 ? (
          <div className="empty-panel">
            <span className="empty-panel__icon" aria-hidden="true">
              <Mail size={22} />
            </span>
            <h3>还没有邮箱</h3>
            <p>领取第一个邮箱，开始接收发送给 Agent 的邮件。</p>
            <Link to="/mailboxes" className="btn btn--primary btn--sm">
              领取邮箱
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
  return (
    <div className="page-skeleton" role="status" aria-label="正在加载总览">
      <span className="skeleton skeleton--eyebrow" />
      <span className="skeleton skeleton--title" />
      <span className="skeleton skeleton--desc" />
      <div className="skeleton skeleton--hero" />
      <div className="mailbox-grid">
        <span className="skeleton skeleton--card" />
        <span className="skeleton skeleton--card" />
      </div>
      <span className="sr-only">正在加载…</span>
    </div>
  );
}
