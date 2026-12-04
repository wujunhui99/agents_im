import { MessageCircle } from 'lucide-react';
import { useI18n } from '../../../i18n';
import type { UserApi, UserProfile } from '../../../api/user';
import { Avatar } from '../../../components/ui/Avatar';
import { Badge } from '../../../components/ui/Badge';
import { Button } from '../../../components/ui/Button';
import { Card } from '../../../components/ui/Card';
import { ListItem } from '../../../components/ui/ListItem';
import { SearchBox } from '../../../components/ui/SearchBox';
import type { Conversation } from '../../../models/messages';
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
}: {
  conversations: Conversation[];
  status: string;
  /** 首次加载已成功结束；只有此时才显示「暂无会话」空态，避免加载中/失败时误导。 */
  emptyStateReady: boolean;
  userApi: UserApi;
  showStartChat: boolean;
  onOpenStartChat: () => void;
  onCloseStartChat: () => void;
  onStartChat: (profile: UserProfile) => void;
  onSelect: (conversationId: string) => void;
}) {
  const { t } = useI18n();
  const isEmpty = conversations.length === 0;
  // 「暂无会话」只保留一处：加载成功且确实为空时用空态卡片承载；
  // 连接状态（重连/已重连等）仍显示在顶部状态行，但不再重复输出空态文案。
  const showEmptyState = isEmpty && emptyStateReady;
  const showStatus = status !== '' && !(showEmptyState && status === t('messages.status.empty'));
  return (
    <div className="page-stack conversation-list-page">
      <SearchBox placeholder={t('messages.search.placeholder')} />
      {showStartChat ? <StartChatPanel userApi={userApi} onStartChat={onStartChat} onClose={onCloseStartChat} /> : null}
      {showStatus ? (
        <p className="inline-status" role="status">
          {status}
        </p>
      ) : null}
      {showEmptyState ? (
        <div className="empty-state empty-state-action">
          <p>{t('messages.list.empty')}</p>
          <Button className="compact-command" type="button" onClick={onOpenStartChat}>
            <MessageCircle size={17} />
            <span>{t('messages.action.startChat')}</span>
          </Button>
        </div>
      ) : null}
      {isEmpty ? null : (
        <Card className="list-card conversation-list" role="list" aria-label={t('messages.list.aria')}>
          {conversations.map((item) => (
            <div className="conversation-list-item" role="listitem" key={item.id}>
              <ListItem
                className="conversation-row conversation-button"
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
                    <time>{item.time}</time>
                  </span>
                }
                supportingText={
                  <>
                    {item.previewOrigin === 'ai' ? (
                      <span className="conversation-origin-badge">AI Agent</span>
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
          ))}
        </Card>
      )}
    </div>
  );
}
