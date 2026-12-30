import {
  ArrowLeft,
  CircleAlert,
  Inbox,
  MailOpen,
  Paperclip,
  RefreshCw,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { isAuthFailureError } from '../api/client';
import type {
  ListMessagesParams,
  MailAgent,
  MailApi,
  Mailbox,
  MailMessage,
  MailMessageSummary,
} from '../api/mail';
import { describeGenericError } from '../utils/errors';
import { formatBytes, formatDateTime, formatMailListTime, initials } from '../utils/format';
import { LinkifiedText } from './LinkifiedText';
import { SandboxedHtml } from './SandboxedHtml';

const PAGE_SIZE = 20;

type DetailState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'ready'; message: MailMessage }
  | { status: 'error'; error: string };

type InboxDrawerProps = {
  mailbox: Mailbox;
  api: MailApi;
  onClose: () => void;
} & (
  | { agent: MailAgent; organizationId?: undefined }
  | { organizationId: string; agent?: undefined }
);

export function InboxDrawer({ agent, organizationId, mailbox, api, onClose }: InboxDrawerProps) {
  const shared = typeof organizationId === 'string' && organizationId !== '';
  const agentID = agent?.agent_id ?? '';
  const [messages, setMessages] = useState<MailMessageSummary[]>([]);
  const [nextCursor, setNextCursor] = useState('');
  const [listState, setListState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [listError, setListError] = useState('');
  const [loadingMore, setLoadingMore] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detail, setDetail] = useState<DetailState>({ status: 'idle' });
  const closeRef = useRef<HTMLButtonElement | null>(null);
  const listRequest = useRef(0);
  const detailRequest = useRef(0);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const listPage = useCallback(
    (params: ListMessagesParams) => {
      if (shared) {
        return api.listOrganizationMessages(organizationId, mailbox.id, params);
      }
      return api.listMessages(agentID, mailbox.id, params);
    },
    [api, agentID, mailbox.id, organizationId, shared],
  );

  const loadFirstPage = useCallback(async () => {
    const requestId = ++listRequest.current;
    setListState('loading');
    setListError('');
    setMessages([]);
    setNextCursor('');
    try {
      const page = await listPage({ limit: PAGE_SIZE });
      if (requestId !== listRequest.current) {
        return;
      }
      setMessages(page.messages ?? []);
      setNextCursor(page.next_cursor || '');
      setListState('ready');
    } catch (error) {
      if (requestId !== listRequest.current || isAuthFailureError(error)) {
        return;
      }
      setListError(describeGenericError(error, '邮件列表加载失败，请稍后重试。'));
      setListState('error');
    }
  }, [listPage]);

  useEffect(() => {
    setSelectedId(null);
    setDetail({ status: 'idle' });
    void loadFirstPage();
    return () => {
      listRequest.current += 1;
      detailRequest.current += 1;
    };
  }, [loadFirstPage]);

  // Modal behaviour: lock scroll, Escape closes, focus moves to the close
  // button and returns to the opener when the drawer unmounts.
  useEffect(() => {
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    closeRef.current?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        onCloseRef.current();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.body.style.overflow = previousOverflow;
      document.removeEventListener('keydown', onKeyDown);
      previousFocus?.focus?.();
    };
  }, []);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) {
      return;
    }
    const requestId = listRequest.current;
    setLoadingMore(true);
    setListError('');
    try {
      const page = await listPage({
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
      setNextCursor(page.next_cursor || '');
    } catch (error) {
      if (requestId === listRequest.current && !isAuthFailureError(error)) {
        setListError(describeGenericError(error, '加载更多邮件失败，请稍后重试。'));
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
        const result = shared
          ? await api.readOrganizationMessage(organizationId, mailbox.id, summary.id)
          : await api.readMessage(agentID, mailbox.id, summary.id);
        if (requestId !== detailRequest.current) {
          return;
        }
        setDetail({ status: 'ready', message: result.message });
        // Owner reads mark the message read; shared organization reads are
        // read-only and must not fake a local read-state change.
        if (!shared) {
          setMessages((previous) =>
            previous.map((item) => (item.id === summary.id ? { ...item, is_read: true } : item)),
          );
        }
      } catch (error) {
        if (requestId !== detailRequest.current || isAuthFailureError(error)) {
          return;
        }
        setDetail({
          status: 'error',
          error: describeGenericError(error, '邮件读取失败，请稍后重试。'),
        });
      }
    },
    [api, agentID, mailbox.id, organizationId, shared],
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

  return createPortal(
    <div
      className="inbox-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <section
        className={`inbox-drawer${selectedId ? ' inbox-drawer--reading' : ''}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="inbox-title"
      >
        <header className="inbox-head">
          <span className="inbox-head__icon" aria-hidden="true">
            <Inbox size={18} />
          </span>
          <div className="inbox-head__meta">
            <h2 id="inbox-title" className="mono">
              {mailbox.address}
            </h2>
            <p>
              {shared ? '组织共享 · 只读' : 'Inbox'} · <span className="mono">{mailbox.domain}</span>
              {mailbox.status === 'read_only' ? ' · 只读' : ''}
            </p>
          </div>
          <button
            ref={closeRef}
            type="button"
            className="icon-btn"
            onClick={onClose}
            aria-label="关闭收件箱"
          >
            <X size={18} aria-hidden="true" />
          </button>
        </header>

        <div className={`inbox-body${selectedId ? ' inbox-body--reading' : ''}`}>
          <div className="inbox-list" aria-label="邮件列表">
            {listState === 'loading' ? (
              <div className="inbox-skeleton" aria-label="正在加载邮件">
                {Array.from({ length: 4 }).map((_, index) => (
                  <div className="inbox-skeleton__row" key={index}>
                    <span className="skeleton skeleton--line skeleton--short" />
                    <span className="skeleton skeleton--line" />
                    <span className="skeleton skeleton--line skeleton--mid" />
                  </div>
                ))}
              </div>
            ) : null}

            {listState === 'error' ? (
              <div className="inbox-state" role="alert">
                <span className="inbox-state__icon inbox-state__icon--warning" aria-hidden="true">
                  <CircleAlert size={22} />
                </span>
                <h3>无法加载邮件列表</h3>
                <p>{listError || '邮件列表加载失败，请稍后重试。'}</p>
                <button
                  type="button"
                  className="btn btn--secondary btn--sm"
                  onClick={() => {
                    void loadFirstPage();
                  }}
                >
                  <RefreshCw size={14} aria-hidden="true" />
                  重试
                </button>
              </div>
            ) : null}

            {listState === 'ready' && messages.length === 0 ? (
              <div className="inbox-state inbox-state--empty">
                <span className="inbox-state__icon" aria-hidden="true">
                  <Inbox size={24} />
                </span>
                <h3>收件箱是空的</h3>
                <p>这个邮箱还没有收到任何邮件。新邮件送达后会出现在这里。</p>
              </div>
            ) : null}

            {listState === 'ready' && messages.length > 0 ? (
              <div className="inbox-list__scroll">
                {listError ? (
                  <div className="inbox-list__notice alert alert--error" role="alert">
                    <CircleAlert size={15} aria-hidden="true" />
                    <span>{listError}</span>
                  </div>
                ) : null}
                {messages.map((message) => (
                  <MessageItem
                    key={message.id}
                    message={message}
                    active={selectedId === message.id}
                    onOpen={openMessage}
                  />
                ))}
                {nextCursor ? (
                  <div className="inbox-list__more">
                    <button
                      type="button"
                      className="btn btn--secondary btn--sm btn--block"
                      onClick={() => {
                        void loadMore();
                      }}
                      disabled={loadingMore}
                    >
                      {loadingMore ? (
                        <>
                          <span className="spinner" aria-hidden="true" />
                          正在加载…
                        </>
                      ) : (
                        '加载更多'
                      )}
                    </button>
                  </div>
                ) : null}
              </div>
            ) : null}
          </div>

          <div className="inbox-detail" aria-label="邮件详情">
            {selectedId === null ? (
              <div className="inbox-state inbox-state--placeholder">
                <span className="inbox-state__icon" aria-hidden="true">
                  <MailOpen size={26} />
                </span>
                <h3>选择一封邮件开始阅读</h3>
                <p>邮件正文、收件人与附件信息会显示在这里。</p>
              </div>
            ) : null}

            {selectedId !== null && detail.status === 'loading' ? (
              <div className="inbox-state" aria-live="polite">
                <span className="spinner spinner--lg" aria-hidden="true" />
                <p>正在读取邮件…</p>
              </div>
            ) : null}

            {selectedId !== null && detail.status === 'error' ? (
              <div className="inbox-state" role="alert">
                <span className="inbox-state__icon inbox-state__icon--warning" aria-hidden="true">
                  <CircleAlert size={22} />
                </span>
                <h3>无法读取这封邮件</h3>
                <p>{detail.error}</p>
                <div className="inbox-state__actions">
                  <button type="button" className="btn btn--secondary btn--sm" onClick={retryDetail}>
                    <RefreshCw size={14} aria-hidden="true" />
                    重试
                  </button>
                  <button type="button" className="btn btn--ghost btn--sm inbox-back" onClick={backToList}>
                    <ArrowLeft size={14} aria-hidden="true" />
                    返回列表
                  </button>
                </div>
              </div>
            ) : null}

            {selectedId !== null && detail.status === 'ready' ? (
              <MessageDetail message={detail.message} onBack={backToList} />
            ) : null}
          </div>
        </div>
      </section>
    </div>,
    document.body,
  );
}

function MessageItem({
  message,
  active,
  onOpen,
}: {
  message: MailMessageSummary;
  active: boolean;
  onOpen: (message: MailMessageSummary) => void | Promise<void>;
}) {
  return (
    <button
      type="button"
      className={`message-item${active ? ' message-item--active' : ''}${message.is_read ? '' : ' message-item--unread'}`}
      onClick={() => {
        void onOpen(message);
      }}
      aria-current={active ? 'true' : undefined}
    >
      <span className="message-item__top">
        <span className="message-item__sender">
          {!message.is_read ? <span className="unread-dot" role="img" aria-label="未读" /> : null}
          <span className="message-item__name">{message.from_name || message.from}</span>
        </span>
        <span className="message-item__time">{formatMailListTime(message.received_at)}</span>
      </span>
      <span className="message-item__subject">{message.subject || '（无主题）'}</span>
      <span className="message-item__snippet">{message.snippet || '（无预览）'}</span>
      {message.has_attachments ? (
        <span className="message-item__attachment">
          <Paperclip size={12} aria-hidden="true" />
          含附件
        </span>
      ) : null}
    </button>
  );
}

export function MessageDetail({ message, onBack }: { message: MailMessage; onBack?: () => void }) {
  const textBody = message.text_body ?? '';
  const htmlBody = message.html_body ?? '';
  const attachments = message.attachments ?? [];
  const cc = message.cc ?? [];
  const to = message.to ?? [];

  return (
    <article className="mail">
      <div className="mail__toolbar">
        {onBack ? (
          <button type="button" className="btn btn--ghost btn--sm inbox-back" onClick={onBack}>
            <ArrowLeft size={15} aria-hidden="true" />
            返回列表
          </button>
        ) : null}
        <span className="mail__toolbar-spacer" />
      </div>

      <h2 className="mail__subject">{message.subject || '（无主题）'}</h2>

      <div className="mail__meta">
        <span className="avatar avatar--md" aria-hidden="true">
          {initials(message.from_name || message.from)}
        </span>
        <div className="mail__people">
          <p className="mail__from">
            <strong>{message.from_name || message.from}</strong>
            {message.from_name ? <span className="mono mail__from-address">{message.from}</span> : null}
          </p>
          <p className="mail__row">
            <span className="mail__label">收件人</span>
            <span className="mail__addresses">{to.length > 0 ? to.join(', ') : '—'}</span>
          </p>
          {cc.length > 0 ? (
            <p className="mail__row">
              <span className="mail__label">抄送</span>
              <span className="mail__addresses">{cc.join(', ')}</span>
            </p>
          ) : null}
        </div>
        <time className="mail__date" dateTime={message.received_at}>
          {formatDateTime(message.received_at)}
        </time>
      </div>

      {attachments.length > 0 ? (
        <section className="mail__attachments" aria-label="附件">
          <h3 className="mail__section-title">
            <Paperclip size={14} aria-hidden="true" />
            附件 <span>{attachments.length}</span>
          </h3>
          <ul>
            {attachments.map((attachment, index) => (
              <li className="attachment-chip" key={`${attachment.filename}-${index}`}>
                <span className="attachment-chip__icon" aria-hidden="true">
                  <Paperclip size={14} />
                </span>
                <span className="attachment-chip__text">
                  <span className="attachment-chip__name">{attachment.filename}</span>
                  <span className="attachment-chip__meta mono">
                    {attachment.content_type || 'application/octet-stream'} · {formatBytes(attachment.size)}
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      <div className="mail__body">
        {textBody.trim() ? (
          <div className="mail-body mail-body--text">
            <LinkifiedText text={textBody} />
          </div>
        ) : htmlBody.trim() ? (
          <SandboxedHtml html={htmlBody} title={`邮件正文：${message.subject || '无主题'}`} />
        ) : (
          <p className="mail__empty-body">（这封邮件没有正文内容）</p>
        )}
      </div>
    </article>
  );
}
