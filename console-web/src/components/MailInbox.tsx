import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { ArrowLeft, CircleAlert, Inbox, MailOpen, Paperclip, RefreshCw, X } from 'lucide-react';
import type {
  MailApi,
  MailMailbox,
  MailMessage,
  MailMessageSummary,
} from '../api/agents';
import { useI18n } from '../i18n';
import { formatFileSize, formatMailListTime, formatMailTimestamp } from '../utils/format';
import { SandboxedHtml } from './SandboxedHtml';

const PAGE_SIZE = 20;

type DetailState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'ready'; message: MailMessage }
  | { status: 'error'; error: string };

type MailInboxProps = {
  api: MailApi;
  agentId: string;
  mailbox: MailMailbox & { id: string };
  onClose: () => void;
};

/**
 * In-console inbox for one Agent mailbox. It talks to the mail BFF with the
 * console session token, so reading mail never leaves console.agtim.io and
 * never depends on the separate mail-web login state.
 */
export function MailInbox({ api, agentId, mailbox, onClose }: MailInboxProps) {
  const { t } = useI18n();
  const mailboxId = mailbox.id;
  const [messages, setMessages] = useState<MailMessageSummary[]>([]);
  const [nextCursor, setNextCursor] = useState('');
  const [listStatus, setListStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [listError, setListError] = useState('');
  const [loadingMore, setLoadingMore] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detail, setDetail] = useState<DetailState>({ status: 'idle' });
  const listRequest = useRef(0);
  const detailRequest = useRef(0);

  const loadFirstPage = useCallback(async () => {
    const requestId = ++listRequest.current;
    setListStatus('loading');
    setListError('');
    setMessages([]);
    setNextCursor('');
    setSelectedId(null);
    setDetail({ status: 'idle' });
    detailRequest.current += 1;
    try {
      const page = await api.listMessages(agentId, mailboxId, { limit: PAGE_SIZE });
      if (requestId !== listRequest.current) {
        return;
      }
      setMessages(page.messages ?? []);
      setNextCursor(page.next_cursor ?? '');
      setListStatus('ready');
    } catch (error) {
      if (requestId !== listRequest.current) {
        return;
      }
      setListError(describeError(error, t('admin.mail.listError')));
      setListStatus('error');
    }
  }, [api, agentId, mailboxId, t]);

  useEffect(() => {
    void loadFirstPage();
    return () => {
      listRequest.current += 1;
      detailRequest.current += 1;
    };
  }, [loadFirstPage]);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) {
      return;
    }
    const requestId = listRequest.current;
    setLoadingMore(true);
    setListError('');
    try {
      const page = await api.listMessages(agentId, mailboxId, {
        limit: PAGE_SIZE,
        cursor: nextCursor,
      });
      if (requestId !== listRequest.current) {
        return;
      }
      const incoming = page.messages ?? [];
      setMessages((previous) => {
        const known = new Set(previous.map((item) => item.id));
        return [...previous, ...incoming.filter((item) => !known.has(item.id))];
      });
      setNextCursor(page.next_cursor ?? '');
    } catch (error) {
      if (requestId === listRequest.current) {
        setListError(describeError(error, t('admin.mail.listError')));
      }
    } finally {
      if (requestId === listRequest.current) {
        setLoadingMore(false);
      }
    }
  };

  const openMessage = useCallback(
    async (summary: MailMessageSummary) => {
      setSelectedId(summary.id);
      const requestId = ++detailRequest.current;
      setDetail({ status: 'loading' });
      try {
        const result = await api.readMessage(agentId, mailboxId, summary.id);
        if (requestId !== detailRequest.current) {
          return;
        }
        setDetail({ status: 'ready', message: result.message });
        setMessages((previous) =>
          previous.map((item) => (item.id === summary.id ? { ...item, is_read: true } : item)),
        );
      } catch (error) {
        if (requestId !== detailRequest.current) {
          return;
        }
        setDetail({ status: 'error', error: describeError(error, t('admin.mail.messageError')) });
      }
    },
    [api, agentId, mailboxId, t],
  );

  const backToList = () => {
    detailRequest.current += 1;
    setSelectedId(null);
    setDetail({ status: 'idle' });
  };

  const retryDetail = () => {
    const summary = messages.find((item) => item.id === selectedId);
    if (summary) {
      void openMessage(summary);
    }
  };

  const address = mailbox.address || mailbox.id;

  return (
    <section
      className="admin-detail-panel admin-mail-inbox"
      aria-label={t('admin.mail.inboxAria', { address })}
    >
      <header className="admin-mail-inbox-header">
        <div>
          <h3>
            <Inbox aria-hidden="true" size={18} />
            {' '}
            {address}
          </h3>
          <p className="admin-page-copy">
            {[
              mailbox.domain,
              mailbox.status === 'read_only' ? t('admin.mail.readOnly') : '',
            ]
              .filter(Boolean)
              .join(' · ')}
          </p>
        </div>
        <button
          type="button"
          className="admin-secondary-button"
          onClick={onClose}
          aria-label={t('admin.mail.closeInbox')}
        >
          <X aria-hidden="true" size={16} />
        </button>
      </header>

      <div className="admin-mail-inbox-body">
        <div className="admin-mail-message-list" role="region" aria-label={t('admin.mail.messagesAria')}>
          {listStatus === 'loading' ? <p className="admin-status">{t('admin.mail.loadingMessages')}</p> : null}

          {listStatus === 'error' ? (
            <div className="admin-mail-state" role="alert">
              <CircleAlert aria-hidden="true" size={20} />
              <p>{listError || t('admin.mail.listError')}</p>
              <button type="button" className="admin-secondary-button" onClick={() => void loadFirstPage()}>
                <RefreshCw aria-hidden="true" size={14} />
                {t('admin.mail.retry')}
              </button>
            </div>
          ) : null}

          {listStatus === 'ready' && messages.length === 0 ? (
            <div className="admin-mail-state">
              <Inbox aria-hidden="true" size={24} />
              <h4>{t('admin.mail.emptyInboxTitle')}</h4>
              <p>{t('admin.mail.emptyInboxDescription')}</p>
            </div>
          ) : null}

          {listStatus === 'ready' && messages.length > 0 ? (
            <>
              {listError ? (
                <p className="admin-error" role="alert">
                  {listError}
                </p>
              ) : null}
              {messages.map((message) => (
                <button
                  type="button"
                  key={message.id}
                  className={`admin-mail-message-item${selectedId === message.id ? ' admin-mail-message-item-active' : ''}${message.is_read ? '' : ' admin-mail-message-item-unread'}`}
                  onClick={() => void openMessage(message)}
                  aria-current={selectedId === message.id ? 'true' : undefined}
                >
                  <span className="admin-mail-message-item-top">
                    <span className="admin-mail-message-item-sender">
                      {message.is_read ? null : (
                        <span className="admin-mail-unread-dot" role="img" aria-label={t('admin.mail.unread')} />
                      )}
                      {message.from_name || message.from}
                    </span>
                    <span className="admin-mail-message-item-time">
                      {formatMailListTime(message.received_at)}
                    </span>
                  </span>
                  <span className="admin-mail-message-item-subject">
                    {message.subject || t('admin.mail.noSubject')}
                  </span>
                  <span className="admin-mail-message-item-snippet">
                    {message.snippet || t('admin.mail.noPreview')}
                  </span>
                  {message.has_attachments ? (
                    <span className="admin-mail-message-item-attachment">
                      <Paperclip aria-hidden="true" size={12} />
                      {t('admin.mail.hasAttachments')}
                    </span>
                  ) : null}
                </button>
              ))}
              {nextCursor ? (
                <button
                  type="button"
                  className="admin-secondary-button"
                  onClick={() => void loadMore()}
                  disabled={loadingMore}
                >
                  {loadingMore ? t('admin.mail.loadingMore') : t('admin.mail.loadMore')}
                </button>
              ) : null}
            </>
          ) : null}
        </div>

        <div className="admin-mail-message-detail" role="region" aria-label={t('admin.mail.messageAria')}>
          {selectedId === null ? (
            <div className="admin-mail-state">
              <MailOpen aria-hidden="true" size={26} />
              <h4>{t('admin.mail.selectMessageTitle')}</h4>
              <p>{t('admin.mail.selectMessageDescription')}</p>
            </div>
          ) : null}
          {selectedId !== null && detail.status === 'loading' ? (
            <p className="admin-status" aria-live="polite">
              {t('admin.mail.loadingMessage')}
            </p>
          ) : null}
          {selectedId !== null && detail.status === 'error' ? (
            <div className="admin-mail-state" role="alert">
              <CircleAlert aria-hidden="true" size={20} />
              <p>{detail.error || t('admin.mail.messageError')}</p>
              <button type="button" className="admin-secondary-button" onClick={retryDetail}>
                <RefreshCw aria-hidden="true" size={14} />
                {t('admin.mail.retry')}
              </button>
            </div>
          ) : null}
          {selectedId !== null && detail.status === 'ready' ? (
            <MessageDetail message={detail.message} onBack={backToList} />
          ) : null}
        </div>
      </div>
    </section>
  );
}

function MessageDetail({ message, onBack }: { message: MailMessage; onBack: () => void }) {
  const { t } = useI18n();
  const textBody = message.text_body ?? '';
  const htmlBody = message.html_body ?? '';
  const attachments = message.attachments ?? [];
  const to = message.to ?? [];
  const cc = message.cc ?? [];
  const subject = message.subject || t('admin.mail.noSubject');

  return (
    <article className="admin-mail-message">
      <div className="admin-mail-message-toolbar">
        <button type="button" className="admin-secondary-button" onClick={onBack}>
          <ArrowLeft aria-hidden="true" size={15} />
          {t('admin.mail.backToList')}
        </button>
      </div>
      <h3 className="admin-mail-message-subject">{subject}</h3>
      <dl className="admin-definition-grid">
        <dt>{t('admin.mail.from')}</dt>
        <dd>{message.from_name ? `${message.from_name} <${message.from}>` : message.from}</dd>
        <dt>{t('admin.mail.to')}</dt>
        <dd>{to.length > 0 ? to.join(', ') : '—'}</dd>
        {cc.length > 0 ? (
          <>
            <dt>{t('admin.mail.cc')}</dt>
            <dd>{cc.join(', ')}</dd>
          </>
        ) : null}
        <dt>{t('admin.mail.receivedAt')}</dt>
        <dd>{formatMailTimestamp(message.received_at)}</dd>
      </dl>
      {attachments.length > 0 ? (
        <section className="admin-mail-attachments" aria-label={t('admin.mail.attachmentsAria')}>
          <h4>
            <Paperclip aria-hidden="true" size={14} />
            {' '}
            {t('admin.mail.attachmentsTitle')} ({attachments.length})
          </h4>
          <ul className="admin-mail-attachment-list">
            {attachments.map((attachment, index) => (
              <li key={`${attachment.filename ?? 'attachment'}-${index}`}>
                {[
                  attachment.filename || '—',
                  attachment.content_type || '',
                  typeof attachment.size === 'number' ? formatFileSize(attachment.size) : '',
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </li>
            ))}
          </ul>
        </section>
      ) : null}
      <div className="admin-mail-body">
        {textBody.trim() ? (
          <div className="admin-mail-body-text">
            <LinkifiedText text={textBody} />
          </div>
        ) : htmlBody.trim() ? (
          <SandboxedHtml html={htmlBody} title={t('admin.mail.messageBodyFrame', { subject })} />
        ) : (
          <p className="admin-empty">{t('admin.mail.noBody')}</p>
        )}
      </div>
    </article>
  );
}

const URL_PATTERN = /(https?:\/\/[^\s<>"']+)/g;

function LinkifiedText({ text }: { text: string }) {
  const parts = text.split(URL_PATTERN);
  const nodes: ReactNode[] = parts.map((part, index) => {
    if (index % 2 === 1) {
      return (
        <a key={`${index}-${part}`} href={part} target="_blank" rel="noopener noreferrer">
          {part}
        </a>
      );
    }
    return part;
  });
  return <>{nodes}</>;
}

function describeError(error: unknown, fallback: string) {
  const message = error instanceof Error ? error.message.trim() : '';
  return message ? `${fallback}: ${message}` : fallback;
}
