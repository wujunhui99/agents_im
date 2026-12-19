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
  const [status, setStatus] = useState(() => t('messages.startChat.hint'));
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = query.trim();
    if (!trimmed) {
      setResult(null);
      setStatus(t('messages.startChat.emailRequired'));
      return;
    }
    setSubmitting(true);
    setStatus(t('messages.startChat.searching'));
    try {
      const profile = await userApi.getPublicProfileByEmail(trimmed);
      setResult(profile);
      setStatus(t('messages.startChat.found', { name: profileDisplayName(profile) }));
    } catch (error) {
      setResult(null);
      setStatus(
        error instanceof Error && error.message.trim()
          ? error.message
          : t('messages.startChat.notFound', { email: trimmed }),
      );
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <section className="start-chat-card" aria-label={t('messages.startChat.aria')}>
      <div className="start-chat-heading">
        <h2>{t('messages.startChat.title')}</h2>
        <Button type="button" className="text-command" variant="text" onClick={onClose}>
          {t('messages.startChat.close')}
        </Button>
      </div>
      <form className="identifier-search-form" onSubmit={handleSubmit} noValidate>
        <TextField
          label={t('messages.startChat.searchLabel')}
          hideLabel
          placeholder={t('messages.startChat.searchPlaceholder')}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          leadingIcon={<Search size={17} />}
          fieldClassName="search-box identifier-field"
        />
        <Button
          className="compact-command"
          type="submit"
          aria-label={t('messages.startChat.searchAction')}
          disabled={submitting}
        >
          <Search size={17} aria-hidden="true" />
          <span>{t('messages.startChat.search')}</span>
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
              alt={t('common.avatarAlt', { name: profileDisplayName(result) })}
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
              aria-label={t('messages.startChat.startAria', { name: profileDisplayName(result) })}
              onClick={() => onStartChat(result)}
            >
              {t('messages.startChat.start')}
            </Button>
          }
        />
      ) : null}
    </section>
  );
}
