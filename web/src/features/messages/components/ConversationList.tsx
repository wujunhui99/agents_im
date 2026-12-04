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
}: {
  conversations: Conversation[];
  status: string;
  userApi: UserApi;
  showStartChat: boolean;
  onOpenStartChat: () => void;
  onCloseStartChat: () => void;
  onStartChat: (profile: UserProfile) => void;
  onSelect: (conversationId: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="page-stack">
      <SearchBox placeholder={t('messages.search.placeholder')} />
      {showStartChat ? <StartChatPanel userApi={userApi} onStartChat={onStartChat} onClose={onCloseStartChat} /> : null}
      <p className="inline-status" role="status">
        {status}
      </p>
      {conversations.length === 0 ? (
        <div className="empty-state empty-state-action">
          <p>{t('messages.list.empty')}</p>
          <Button className="compact-command" type="button" onClick={onOpenStartChat}>
            <MessageCircle size={17} />
            <span>{t('messages.action.startChat')}</span>
          </Button>
        </div>
      ) : null}
      <Card className="list-card conversation-list" role="list" aria-label={t('messages.list.aria')}>
        {conversations.map((item) => (
          <div className="conversation-list-item" role="listitem" key={item.id}>
            <ListItem
              className="conversation-row conversation-button"
              onClick={() => onSelect(item.id)}
              leading={<Avatar label={item.avatar} color={item.color} src={item.avatarUrl} alt={t('common.avatarAlt', { name: item.title })} />}
              headline={
                <span className="row-title-line">
                  <span>{item.title}</span>
                  <time>{item.time}</time>
                </span>
              }
              supportingText={
                <>
                  {item.previewOrigin === 'ai' ? <span className="conversation-origin-badge">AI Agent</span> : null}
                  {item.previewOrigin === 'system' ? <span className="conversation-origin-badge conversation-origin-system">{t('messages.origin.system')}</span> : null}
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
    </div>
  );
}
