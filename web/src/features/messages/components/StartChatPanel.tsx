import { Search } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import type { UserApi, UserProfile } from '../../../api/user';
import { Avatar } from '../../../components/ui/Avatar';
import { Button } from '../../../components/ui/Button';
import { ListItem } from '../../../components/ui/ListItem';
import { TextField } from '../../../components/ui/TextField';
import { useI18n } from '../../../i18n';
import { avatarText, profileDisplayName, profileHandle } from '../../../utils/profileDisplay';

export function StartChatPanel({
  userApi,
  onStartChat,
  onClose,
}: {
  userApi: UserApi;
  onStartChat: (profile: UserProfile) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const [result, setResult] = useState<UserProfile | null>(null);
  const [status, setStatus] = useState('输入邮箱搜索用户');
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = query.trim();
    if (!trimmed) {
      setResult(null);
      setStatus('请输入邮箱');
      return;
    }
    setSubmitting(true);
    setStatus('正在搜索用户');
    try {
      const profile = await userApi.getPublicProfileByEmail(trimmed);
      setResult(profile);
      setStatus(`找到 ${profileDisplayName(profile)}`);
    } catch (error) {
      setResult(null);
      setStatus(error instanceof Error ? error.message : `未找到 ${trimmed}`);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <section className="start-chat-card" aria-label="发起聊天">
      <div className="start-chat-heading">
        <h2>发起聊天</h2>
        <Button type="button" className="text-command" variant="text" onClick={onClose}>
          关闭
        </Button>
      </div>
      <form className="identifier-search-form" onSubmit={handleSubmit}>
        <TextField
          label="按邮箱搜索聊天对象"
          hideLabel
          placeholder="输入邮箱"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          leadingIcon={<Search size={17} />}
          fieldClassName="search-box identifier-field"
        />
        <Button className="compact-command" type="submit" aria-label="搜索聊天对象" disabled={submitting}>
          <Search size={17} />
          <span>搜索</span>
        </Button>
      </form>
      <p className="inline-status" role="status">
        {status}
      </p>
      {result ? (
        <ListItem
          className="search-result"
          leading={
            <Avatar
              label={avatarText(profileDisplayName(result))}
              color="blue"
              src={result.avatar_url}
              alt={`${profileDisplayName(result)} 头像`}
            />
          }
          headline={profileDisplayName(result)}
          supportingText={
            <span className="friend-supporting-lines">
              <span>{profileHandle(result) || t('contacts.profile.empty')}</span>
              {result.account_type ? <span>{t(`common.accountType.${result.account_type}`)}</span> : null}
            </span>
          }
          trailing={
            <Button
              className="text-command"
              variant="tonal"
              size="small"
              aria-label={`发起聊天 ${profileDisplayName(result)}`}
              onClick={() => onStartChat(result)}
            >
              发起聊天
            </Button>
          }
        />
      ) : null}
    </section>
  );
}
