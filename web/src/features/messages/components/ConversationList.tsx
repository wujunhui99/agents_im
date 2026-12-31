import { MessageCircle } from 'lucide-react';
import type { ReactNode } from 'react';
import { useI18n } from '../../../i18n';
import type { UserApi, UserProfile } from '../../../api/user';
import { Avatar } from '../../../components/ui/Avatar';
import { Badge } from '../../../components/ui/Badge';
import { Button } from '../../../components/ui/Button';
import { Card } from '../../../components/ui/Card';
import { EmptyState, ErrorState } from '../../../components/ui/ErrorState';
import { ListItem } from '../../../components/ui/ListItem';
import { SearchBox } from '../../../components/ui/SearchBox';
import { ConversationListSkeleton } from '../../../components/ui/Skeleton';
import type { Conversation } from '../../../models/messages';
import { formatRelativeTime } from '../../../utils/time';
import { StartChatPanel } from './StartChatPanel';

export function ConversationList({
  conversations,
  status,
  userApi,
  showStartChat,
  onOpenStartChat,
  onCloseStartChat,
  onStartChat,
  onSelect,
  emptyStateReady,
  query = '',
  onQueryChange,
  isSearching = false,
  error = '',
  retrying = false,
  onRetry,
  workspaceSwitcher,
  agentMode = false,
}: {
  conversations: Conversation[];
  status: string;
  /** First load finished successfully; only then may an empty state be shown. */
  emptyStateReady: boolean;
  userApi: UserApi;
  showStartChat: boolean;
  onOpenStartChat: () => void;
  onCloseStartChat: () => void;
  onStartChat: (profile: UserProfile) => void;
  onSelect: (conversationId: string) => void;
  query?: string;
  onQueryChange?: (value: string) => void;
  isSearching?: boolean;
  error?: string;
  retrying?: boolean;
  onRetry?: () => void;
  workspaceSwitcher?: ReactNode;
  /** Agent mode labels human-authored messages and omits human-only chat starters. */
  agentMode?: boolean;
}) {
  const { t, locale, formatDate } = useI18n();
  const hasQuery = query.trim() !== '';
  const hasConversations = conversations.length > 0;
  const showEmptyState = !hasQuery && !hasConversations && emptyStateReady && !error;
  const showSearchEmpty = hasQuery && !hasConversations && !error;
  const showSkeleton = !error && !emptyStateReady && !hasConversations;
  // Success/connection banners are transient and owned by the page; an error
  // never renders alongside an empty state.
  const showStatus = status !== '' && !error;

  return (
    <div className="page-stack conversation-list-page">
      <div className="conversation-hero">
        <div className="conversation-hero-copy">
          <p className="conversation-hero-kicker">{t('messages.hero.kicker')}</p>
          <p className="conversation-hero-title">{t('messages.hero.title')}</p>
          <p className="conversation-hero-subtitle">{t('messages.hero.subtitle')}</p>
        </div>
        <img
          className="conversation-hero-art"
          src="/brand/im-welcome.svg"
          alt=""
          width={640}
          height={200}
          decoding="async"
        />
      </div>
      <div className="conversation-list-toolbar">
        {workspaceSwitcher ? <div className="conversation-workspace">{workspaceSwitcher}</div> : null}
      </div>
      <SearchBox
        placeholder={t('messages.search.placeholder')}
        ariaLabel={t('messages.search.aria')}
        value={query}
        onChange={onQueryChange}
        clearLabel={t('messages.search.clear')}
      />
      {showStartChat && !agentMode ? <StartChatPanel userApi={userApi} onStartChat={onStartChat} onClose={onCloseStartChat} /> : null}
      {showStatus ? (
        <p className="inline-status transient-status" role="status">
          {status}
        </p>
      ) : null}

      {error ? (
        <ErrorState
          title={t('messages.error.title')}
          description={error}
          retryLabel={t('messages.error.retry')}
          onRetry={onRetry}
          retrying={retrying}
        />
      ) : null}

      {showSkeleton ? (
        <div className="conversation-skeleton-wrap">
          <ConversationListSkeleton />
        </div>
      ) : null}

      {showEmptyState ? (
        <EmptyState
          icon={<MessageCircle size={26} />}
          title={t('messages.list.empty')}
          description={t('messages.list.emptyHint')}
          action={
            agentMode ? undefined : (
              <Button className="compact-command" type="button" onClick={onOpenStartChat}>
                <MessageCircle size={17} aria-hidden="true" />
                <span>{t('messages.action.startChat')}</span>
              </Button>
            )
          }
        />
      ) : null}

      {showSearchEmpty ? (
        <EmptyState
          title={t('messages.search.noResults', { query: query.trim() })}
          description={t('messages.search.noResultsHint')}
        />
      ) : null}

      {hasConversations ? (
        <Card
          className="list-card conversation-list"
          role="list"
          aria-label={t('messages.list.aria')}
          aria-busy={isSearching || undefined}
        >
          {conversations.map((item) => {
            const relative = item.lastMessageAt
              ? formatRelativeTime(item.lastMessageAt, { locale, t, formatDate })
              : item.time;
            return (
              <div className="conversation-list-item" role="listitem" key={item.id}>
                <ListItem
                  className="conversation-row conversation-button"
                  ariaLabel={
                    item.preview
                      ? `${t('messages.list.itemAria', { name: item.title })} ${item.preview}`
                      : t('messages.list.itemAria', { name: item.title })
                  }
                  onClick={() => onSelect(item.id)}
                  leading={
                    <Avatar
                      label={item.avatar}
                      color={item.color}
                      src={item.avatarUrl}
                      alt={t('common.avatarAlt', { name: item.title })}
                    />
                  }
                  headline={
                    <span className="row-title-line">
                      <span>{item.title}</span>
                      <time dateTime={item.lastMessageAt ? new Date(item.lastMessageAt).toISOString() : undefined}>
                        {relative}
                      </time>
                    </span>
                  }
                  supportingText={
                    <>
                      {item.previewOrigin === 'ai' ? (
                        <span className="conversation-origin-badge">AI Agent</span>
                      ) : null}
                      {agentMode && item.previewOrigin === 'human' ? (
                        <span className="conversation-origin-badge conversation-origin-human" data-origin="human">
                          {t('messages.chat.humanBadge')}
                        </span>
                      ) : null}
                      {item.previewOrigin === 'system' ? (
                        <span className="conversation-origin-badge conversation-origin-system">
                          {t('messages.origin.system')}
                        </span>
                      ) : null}
                      {item.preview}
                    </>
                  }
                  trailing={
                    item.unread > 0 ? (
                      <Badge tone="error" className="unread-badge">
                        {item.unread}
                      </Badge>
                    ) : null
                  }
                />
              </div>
            );
          })}
        </Card>
      ) : null}
    </div>
  );
}
