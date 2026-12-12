import { ChevronLeft, UserMinus } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import type { Group, GroupMember, GroupsApi } from '../../../api/groups';
import { Avatar } from '../../../components/ui/Avatar';
import { Button } from '../../../components/ui/Button';
import { TextField } from '../../../components/ui/TextField';
import { useI18n } from '../../../i18n';
import type { Conversation } from '../../../models/messages';
import { avatarText } from '../../../utils/profileDisplay';
import { canKickGroupMember, currentGroupRole, groupAnnouncement, groupMemberDisplayName, groupRoleLabel } from '../utils/groupUtils';
import { requiredField } from '../utils/conversationUtils';

export function GroupManagementPanel({
  currentUserId,
  conversation,
  groupsApi,
  onBack,
  onStatus,
  onGroupUpdated,
}: {
  currentUserId: string;
  conversation: Conversation;
  groupsApi: GroupsApi;
  onBack: () => void;
  onStatus: (status: string) => void;
  onGroupUpdated: (group: Group, members: GroupMember[]) => void;
}) {
  const { t, translateError } = useI18n();
  const groupId = requiredField(conversation.groupId, 'groupId');
  const fallbackTitleRef = useRef(conversation.title);
  const [group, setGroup] = useState<Group | null>(null);
  const [members, setMembers] = useState<GroupMember[]>([]);
  const [nameDraft, setNameDraft] = useState(conversation.title);
  const [announcementDraft, setAnnouncementDraft] = useState('');
  const [panelStatus, setPanelStatus] = useState(() => t('messages.group.loading'));
  const [saving, setSaving] = useState(false);
  const [kickingUserId, setKickingUserId] = useState<string | null>(null);
  const currentUserRole = currentGroupRole(group, members, currentUserId);
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin';
  const displayGroupName = group?.name || conversation.title;
  const announcement = groupAnnouncement(group);
  const memberFallback = t('messages.chat.senderFallback');

  useEffect(() => {
    let cancelled = false;
    async function loadDetails() {
      setPanelStatus(t('messages.group.loading'));
      try {
        const [nextGroup, nextMembers] = await Promise.all([groupsApi.getGroup(groupId), groupsApi.listMembers(groupId)]);
        if (cancelled) return;
        const activeMembers = nextMembers.members ?? [];
        setGroup(nextGroup);
        setMembers(activeMembers);
        setNameDraft(nextGroup.name || fallbackTitleRef.current);
        setAnnouncementDraft(groupAnnouncement(nextGroup));
        setPanelStatus(t('messages.group.loaded'));
        onGroupUpdated(nextGroup, activeMembers);
      } catch (error) {
        if (!cancelled) {
          const message = translateError(error, 'messages.group.loadFailed');
          setPanelStatus(message);
          onStatus(message);
        }
      }
    }
    void loadDetails();
    return () => {
      cancelled = true;
    };
  }, [groupId, groupsApi, onGroupUpdated, onStatus, t, translateError]);

  async function reloadAfterKick() {
    const [nextGroup, nextMembers] = await Promise.all([groupsApi.getGroup(groupId), groupsApi.listMembers(groupId)]);
    const activeMembers = nextMembers.members ?? [];
    setGroup(nextGroup);
    setMembers(activeMembers);
    setNameDraft(nextGroup.name || fallbackTitleRef.current);
    setAnnouncementDraft(groupAnnouncement(nextGroup));
    onGroupUpdated(nextGroup, activeMembers);
  }

  async function handleSave(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const nextName = nameDraft.trim();
    if (!nextName) {
      setPanelStatus(t('messages.group.nameRequired'));
      return;
    }
    setSaving(true);
    setPanelStatus(t('messages.group.saving'));
    try {
      const updated = await groupsApi.updateGroup(groupId, { name: nextName, announcement: announcementDraft.trim() });
      setGroup(updated);
      setNameDraft(updated.name || nextName);
      setAnnouncementDraft(groupAnnouncement(updated));
      onGroupUpdated(updated, members);
      setPanelStatus(t('messages.group.saved'));
      onStatus(t('messages.group.saved'));
    } catch (error) {
      const message = translateError(error, 'messages.group.saveFailed');
      setPanelStatus(message);
      onStatus(message);
    } finally {
      setSaving(false);
    }
  }

  async function handleKick(member: GroupMember) {
    const memberName = groupMemberDisplayName(member, memberFallback);
    setKickingUserId(member.user_id);
    setPanelStatus(t('messages.group.kicking', { name: memberName }));
    try {
      await groupsApi.kickMember(groupId, member.user_id);
      await reloadAfterKick();
      const done = t('messages.group.kicked', { name: memberName });
      setPanelStatus(done);
      onStatus(done);
    } catch (error) {
      const message = translateError(error, 'messages.group.kickFailed');
      setPanelStatus(message);
      onStatus(message);
    } finally {
      setKickingUserId(null);
    }
  }

  return (
    <section className="group-management" aria-label={t('messages.group.aria', { name: displayGroupName })}>
      <header
        className="chat-header group-management-header"
        role="banner"
        aria-label={t('messages.group.headerAria', { name: displayGroupName })}
      >
        <Button variant="icon" className="chat-back-button" aria-label={t('messages.group.back')} onClick={onBack}>
          <ChevronLeft size={24} aria-hidden="true" />
        </Button>
        <div className="chat-header-title">
          <Avatar
            label={avatarText(displayGroupName)}
            color="green"
            src={group?.avatar_url || conversation.avatarUrl}
            alt={t('common.avatarAlt', { name: displayGroupName })}
          />
          <h2>{t('messages.group.title')}</h2>
        </div>
      </header>

      <p className="inline-status" role="status">{panelStatus}</p>

      <section className="group-management-summary" aria-label={t('messages.group.summaryAria')}>
        <Avatar
          label={avatarText(displayGroupName)}
          color="green"
          size="large"
          src={group?.avatar_url || conversation.avatarUrl}
          alt={t('common.avatarAlt', { name: displayGroupName })}
        />
        <div className="group-management-summary-text">
          <h3>{displayGroupName}</h3>
          <span>{groupRoleLabel(currentUserRole, t)}</span>
        </div>
      </section>

      {canManage ? (
        <form className="group-management-form" aria-label={t('messages.group.editAria')} onSubmit={handleSave} noValidate>
          <TextField label={t('messages.group.name')} value={nameDraft} onChange={(event) => setNameDraft(event.currentTarget.value)} />
          <TextField
            label={t('messages.group.announcement')}
            value={announcementDraft}
            onChange={(event) => setAnnouncementDraft(event.currentTarget.value)}
          />
          <Button className="compact-command" type="submit" disabled={saving} loading={saving}>
            <span>{saving ? t('messages.group.savingAction') : t('messages.group.save')}</span>
          </Button>
        </form>
      ) : (
        <section className="group-management-readonly" aria-label={t('messages.group.readonlyAria')}>
          <div>
            <span>{t('messages.group.name')}</span>
            <p>{displayGroupName}</p>
          </div>
          <div>
            <span>{t('messages.group.announcement')}</span>
            <p>{announcement || t('messages.group.noAnnouncement')}</p>
          </div>
        </section>
      )}

      <section className="group-management-members" aria-label={t('messages.group.membersAria')}>
        <div className="panel-heading">
          <h2>{t('messages.group.members')}</h2>
          <span>{t('messages.group.memberCount', { count: members.length })}</span>
        </div>
        <div className="group-member-grid" data-testid="group-member-grid">
          {members.map((member) => {
            const memberName = groupMemberDisplayName(member, memberFallback);
            const roleLabel = groupRoleLabel(member.role, t);
            const kickable = canKickGroupMember(currentUserRole, member, currentUserId);
            return (
              <article
                className="group-member-card"
                data-testid="group-member-card"
                key={member.user_id}
                aria-label={`${memberName} ${roleLabel}`}
              >
                <Avatar
                  label={avatarText(memberName)}
                  color={member.role === 'owner' ? 'orange' : member.role === 'admin' ? 'purple' : 'green'}
                  src={member.avatar_url}
                  alt={t('common.avatarAlt', { name: memberName })}
                />
                <span className="group-member-name">{memberName}</span>
                <span className="group-member-role">{roleLabel}</span>
                {kickable ? (
                  <Button
                    className="group-member-kick-button"
                    variant="icon"
                    size="small"
                    type="button"
                    aria-label={t('messages.group.kickAria', { name: memberName })}
                    disabled={kickingUserId === member.user_id}
                    onClick={() => handleKick(member)}
                  >
                    <UserMinus size={15} aria-hidden="true" />
                  </Button>
                ) : null}
              </article>
            );
          })}
        </div>
      </section>
    </section>
  );
}
