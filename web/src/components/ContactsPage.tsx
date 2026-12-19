import { memo, useCallback, useEffect, useMemo, useState, type ComponentType, type FormEvent } from 'react';
import { Check, ChevronRight, Megaphone, Search, Tag, UserPlus, UsersRound } from 'lucide-react';
import type { ContactsApi, Friendship, FriendRequestDecisionData } from '../api/contacts';
import { createContactsApi } from '../api/contacts';
import type { Group, GroupsApi } from '../api/groups';
import { createGroupsApi } from '../api/groups';
import type { UserApi, UserProfile } from '../api/user';
import { createUserApi } from '../api/user';
import { Avatar } from './ui/Avatar';
import { ErrorState } from './ui/ErrorState';
import { ContactListSkeleton } from './ui/Skeleton';
import { Button } from './ui/Button';
import { Card } from './ui/Card';
import { ListItem } from './ui/ListItem';
import { TextField } from './ui/TextField';
import { useI18n } from '../i18n';
import { avatarText, firstNonEmpty, profileDisplayName, profileHandle } from '../utils/profileDisplay';

type Friend = {
  userId: string;
  name: string;
  handle?: string;
  initial: string;
  avatar: string;
  avatarUrl?: string;
  accountType?: UserProfile['account_type'];
  profile?: UserProfile;
};

type ContactEntry = {
  id: 'new' | 'groups' | 'tags' | 'official';
  labelKey: string;
  helperKey: string;
  accent: string;
  icon: ComponentType<{ size?: number }>;
  available: boolean;
};

type ContactsPageProps = {
  userApi?: UserApi;
  contactsApi?: ContactsApi;
  groupsApi?: GroupsApi;
  /** 当前组织上下文：只过滤群聊列表，不改变身份；空 = 个人模式。 */
  orgId?: string;
  orgName?: string;
  onStartChat?: (profile: UserProfile) => void;
  onOpenGroup?: (group: Group) => void;
};

const contactEntries: ContactEntry[] = [
  {
    id: 'new',
    labelKey: 'contacts.entry.newFriends.label',
    helperKey: 'contacts.entry.newFriends.helper',
    accent: 'orange',
    icon: UserPlus,
    available: true,
  },
  {
    id: 'groups',
    labelKey: 'contacts.entry.groups.label',
    helperKey: 'contacts.entry.groups.helper',
    accent: 'green',
    icon: UsersRound,
    available: true,
  },
  {
    id: 'tags',
    labelKey: 'contacts.entry.tags.label',
    helperKey: 'contacts.entry.tags.helper',
    accent: 'blue',
    icon: Tag,
    available: false,
  },
  {
    id: 'official',
    labelKey: 'contacts.entry.official.label',
    helperKey: 'contacts.entry.official.helper',
    accent: 'gray',
    icon: Megaphone,
    available: false,
  },
];

type AddFriendResult = {
  friendship: Friendship;
  created: boolean;
};

type SearchState = 'idle' | 'pending' | 'accepted';

function ContactsPage({
  userApi = createUserApi(),
  contactsApi = createContactsApi(),
  groupsApi: groupsApiProp,
  orgId,
  orgName,
  onStartChat,
  onOpenGroup,
}: ContactsPageProps) {
  const { t, translateError } = useI18n();
  const groupsApi = useMemo(() => groupsApiProp ?? createGroupsApi(), [groupsApiProp]);
  const [friends, setFriends] = useState<Friend[]>([]);
  const [friendStatus, setFriendStatus] = useState(() => t('contacts.friends.loading'));
  const [friendError, setFriendError] = useState('');
  const [openingFriendId, setOpeningFriendId] = useState<string | null>(null);
  const [incomingRequests, setIncomingRequests] = useState<Friendship[]>([]);
  const [outgoingRequests, setOutgoingRequests] = useState<Friendship[]>([]);
  const [requestStatus, setRequestStatus] = useState(() => t('contacts.requests.loading'));
  const [requestError, setRequestError] = useState('');
  const [decidingRequestId, setDecidingRequestId] = useState<string | null>(null);
  const [showGroups, setShowGroups] = useState(false);
  const [groups, setGroups] = useState<Group[]>([]);
  const [groupStatus, setGroupStatus] = useState(() => t('contacts.groups.loading'));
  const [groupError, setGroupError] = useState('');
  const [selectedGroupMemberIds, setSelectedGroupMemberIds] = useState<Set<string>>(() => new Set());
  const [groupName, setGroupName] = useState('');
  const [creatingGroup, setCreatingGroup] = useState(false);

  useEffect(() => {
    let cancelled = false;

    async function loadInitialData() {
      await Promise.all([loadFriends({ cancelled: () => cancelled }), loadFriendRequests({ cancelled: () => cancelled })]);
    }

    void loadInitialData();
    return () => {
      cancelled = true;
    };
  }, [contactsApi]);

  async function loadFriends(options?: { cancelled?: () => boolean }) {
    setFriendStatus(t('contacts.friends.loading'));
    setFriendError('');
    try {
      const response = await contactsApi.listFriends();
      if (options?.cancelled?.()) {
        return;
      }
      const acceptedFriendships = response.friends.filter(isAcceptedFriendship);
      const nextFriends = acceptedFriendships.map(friendshipToFriend);
      setFriends(nextFriends);
      setFriendStatus(acceptedFriendships.length > 0 ? t('contacts.friends.loaded', { count: acceptedFriendships.length }) : t('contacts.friends.empty'));
    } catch (error) {
      if (!options?.cancelled?.()) {
        setFriendError(translateError(error, 'contacts.friends.loadFailed'));
        setFriendStatus('');
      }
    }
  }

  async function loadFriendRequests(options?: { cancelled?: () => boolean }) {
    setRequestStatus(t('contacts.requests.loading'));
    setRequestError('');
    try {
      const response = await contactsApi.listFriendRequests();
      if (options?.cancelled?.()) {
        return;
      }
      setIncomingRequests(response.incoming ?? []);
      setOutgoingRequests(response.outgoing ?? []);
      const total = (response.incoming?.length ?? 0) + (response.outgoing?.length ?? 0);
      setRequestStatus(total > 0 ? t('contacts.requests.loaded', { count: total }) : t('contacts.requests.empty'));
    } catch (error) {
      if (!options?.cancelled?.()) {
        setRequestError(translateError(error, 'contacts.requests.loadFailed'));
        setRequestStatus('');
      }
    }
  }

  async function loadGroups(options?: { cancelled?: () => boolean }) {
    setGroupStatus(t('contacts.groups.loading'));
    setGroupError('');
    try {
      const response = await groupsApi.listGroups(orgId);
      if (options?.cancelled?.()) {
        return;
      }
      const nextGroups = response.groups ?? [];
      setGroups(nextGroups);
      setGroupStatus(nextGroups.length > 0 ? t('contacts.groups.loaded', { count: nextGroups.length }) : t('contacts.groups.empty'));
    } catch (error) {
      if (!options?.cancelled?.()) {
        setGroupError(translateError(error, 'contacts.groups.loadFailed'));
        setGroupStatus('');
      }
    }
  }

  useEffect(() => {
    if (!showGroups) {
      return;
    }
    void loadGroups();
    // loadGroups reads orgId; reload the scoped list when the organization changes.
  }, [orgId, showGroups]);

  async function refreshFriends() {
    await Promise.all([loadFriends(), loadFriendRequests()]);
  }

  async function addFriend(profile: UserProfile): Promise<AddFriendResult> {
    const result = await contactsApi.addFriend(profile.user_id);
    if (isAcceptedFriendship(result.friendship)) {
      setFriends((current) => upsertFriend(current, userProfileToFriend(profile)));
      setFriendStatus(t('contacts.friends.added', { name: profileDisplayName(profile) }));
    } else {
      setOutgoingRequests((current) => upsertFriendship(current, result.friendship));
      setRequestStatus(t('contacts.friends.requestSent', { name: profileDisplayName(profile) }));
      setFriendStatus(t('contacts.friends.requestSent', { name: profileDisplayName(profile) }));
    }
    return result;
  }

  async function acceptFriendRequest(request: Friendship) {
    const requesterID = request.user_id;
    setDecidingRequestId(requesterID);
    setRequestStatus(t('contacts.requests.accepting'));
    try {
      const result = await contactsApi.acceptFriendRequest(requesterID);
      applyAcceptedRequest(result, request);
      setRequestStatus(t('contacts.requests.accepted', { name: profileDisplayName(friendshipToUserProfile(request)) }));
      setFriendStatus(t('contacts.friends.listUpdated'));
    } catch (error) {
      setRequestStatus(translateError(error, 'contacts.requests.acceptFailed'));
    } finally {
      setDecidingRequestId(null);
    }
  }

  async function rejectFriendRequest(request: Friendship) {
    const requesterID = request.user_id;
    setDecidingRequestId(requesterID);
    setRequestStatus(t('contacts.requests.rejecting'));
    try {
      await contactsApi.rejectFriendRequest(requesterID);
      setIncomingRequests((current) => current.filter((item) => item.user_id !== requesterID));
      setRequestStatus(t('contacts.requests.rejected', { name: profileDisplayName(friendshipToUserProfile(request)) }));
    } catch (error) {
      setRequestStatus(translateError(error, 'contacts.requests.rejectFailed'));
    } finally {
      setDecidingRequestId(null);
    }
  }

  function applyAcceptedRequest(result: FriendRequestDecisionData, request: Friendship) {
    setIncomingRequests((current) => current.filter((item) => item.user_id !== request.user_id));
    const profile = friendshipToUserProfile({ ...request, ...result.friendship, friend: request.friend ?? request.friend_profile ?? request.profile });
    setFriends((current) => upsertFriend(current, userProfileToFriend(profile)));
  }

  async function openFriendChat(friend: Friend) {
    if (!onStartChat || openingFriendId) {
      return;
    }

    setOpeningFriendId(friend.userId);
    try {
      const profile = friend.profile ?? friendToUserProfile(friend);
      onStartChat(profile);
      setFriendStatus(t('contacts.friends.opened', { name: profileDisplayName(profile) }));
    } catch (error) {
      setFriendStatus(translateError(error, 'contacts.friends.openFailedGeneric'));
    } finally {
      setOpeningFriendId(null);
    }
  }

  function toggleGroupPanel() {
    setShowGroups((current) => !current);
    void loadGroups();
  }

  // useCallback 稳定引用：群名 keystroke 时该 handler 不变，配合 memo 的 GroupMemberRow
  // 短路掉 200 行成员的重渲染（用 functional setState，无外部依赖）。
  const toggleSelectedGroupMember = useCallback((userId: string) => {
    setSelectedGroupMemberIds((current) => {
      const next = new Set(current);
      if (next.has(userId)) {
        next.delete(userId);
      } else {
        next.add(userId);
      }
      return next;
    });
  }, []);

  function selectAllGroupMembers() {
    setSelectedGroupMemberIds(new Set(friends.map((friend) => friend.userId)));
  }

  async function createSelectedGroup() {
    const memberUserIDs = friends.map((friend) => friend.userId).filter((userId) => selectedGroupMemberIds.has(userId));
    if (memberUserIDs.length === 0) {
      setGroupStatus(t('contacts.groups.selectAtLeastOne'));
      return;
    }
    if (memberUserIDs.length + 1 > 200) {
      setGroupStatus(t('contacts.groups.memberLimit'));
      return;
    }

    const name =
      groupName.trim() || defaultGroupName(friends.filter((friend) => selectedGroupMemberIds.has(friend.userId)), t);
    setCreatingGroup(true);
    setGroupStatus(t('contacts.groups.creatingStatus'));
    try {
      const group = await groupsApi.createGroup({ name, member_user_ids: memberUserIDs });
      setGroups((current) => upsertGroup(current, group));
      setGroupStatus(t('contacts.groups.created', { name: group.name }));
      setGroupName('');
      setSelectedGroupMemberIds(new Set());
      onOpenGroup?.(group);
    } catch (error) {
      setGroupStatus(groupCreateErrorMessage(error, t, translateError));
    } finally {
      setCreatingGroup(false);
    }
  }

  function openGroup(group: Group) {
    onOpenGroup?.(group);
    setGroupStatus(t('contacts.groups.opened', { name: group.name }));
  }

  return (
    <div className="page-stack contacts-page">
      <EmailSearch userApi={userApi} onAddFriend={addFriend} />
      <section className="list-card" aria-label={t('contacts.page.aria')}>
        {contactEntries.map((entry) => (
          <ContactEntryButton key={entry.id} entry={entry} onClick={entry.id === 'groups' ? toggleGroupPanel : undefined} />
        ))}
      </section>
      {showGroups ? (
        <p className="org-context-banner" role="status">
          {orgId
            ? t('contacts.mode.org', { name: orgName || orgId || '' })
            : t('contacts.mode.personal')}
        </p>
      ) : null}
      {showGroups ? (
        <GroupChatPanel
          friends={friends}
          groups={groups}
          groupName={groupName}
          selectedMemberIds={selectedGroupMemberIds}
          status={groupStatus}
          error={groupError}
          onRetry={loadGroups}
          creating={creatingGroup}
          onGroupNameChange={setGroupName}
          onToggleMember={toggleSelectedGroupMember}
          onSelectAll={selectAllGroupMembers}
          onCreate={createSelectedGroup}
          onRefresh={loadGroups}
          onOpenGroup={openGroup}
        />
      ) : null}
      {requestError ? (
        <ErrorState
          title={t('contacts.requests.errorTitle')}
          description={requestError}
          retryLabel={t('contacts.action.retry')}
          onRetry={() => void loadFriendRequests()}
        />
      ) : (
        <FriendRequestsPanel
          incomingRequests={incomingRequests}
          outgoingRequests={outgoingRequests}
          status={requestStatus}
          decidingRequestId={decidingRequestId}
          onRefresh={loadFriendRequests}
          onAccept={acceptFriendRequest}
          onReject={rejectFriendRequest}
        />
      )}
      <section aria-label={t('contacts.friends.aria')}>
        <div className="panel-heading">
          <h2>{t('contacts.friends.title')}</h2>
          <Button className="text-command" variant="tonal" size="small" onClick={refreshFriends}>
            {t('contacts.friends.refresh')}
          </Button>
        </div>
        {friendError ? (
          <ErrorState
            title={t('contacts.friends.errorTitle')}
            description={friendError}
            retryLabel={t('contacts.action.retry')}
            onRetry={() => void loadFriends()}
          />
        ) : (
          <>
            {friendStatus === t('contacts.friends.loading') ? (
              <ContactListSkeleton />
            ) : (
              <p className="inline-status" role="status">
                {friendStatus}
              </p>
            )}
            {friendStatus === t('contacts.friends.loading') ? null : (
              <FriendDirectory friends={friends} openingFriendId={openingFriendId} onOpenFriendChat={openFriendChat} />
            )}
          </>
        )}
      </section>
    </div>
  );
}

function EmailSearch({ userApi, onAddFriend }: { userApi: UserApi; onAddFriend: (profile: UserProfile) => Promise<AddFriendResult> }) {
  const { t, translateError } = useI18n();
  const [query, setQuery] = useState('');
  const [result, setResult] = useState<UserProfile | null>(null);
  const [status, setStatus] = useState(() => t('contacts.search.hint'));
  const [submitting, setSubmitting] = useState(false);
  const [adding, setAdding] = useState(false);
  const [requestStates, setRequestStates] = useState<Map<string, SearchState>>(() => new Map());
  const requestState = result ? requestStates.get(result.user_id) ?? 'idle' : 'idle';
  const addButtonLabel =
    requestState === 'accepted'
      ? t('contacts.search.added')
      : requestState === 'pending'
        ? t('contacts.search.pending')
        : adding
          ? t('contacts.search.addingShort')
          : t('contacts.search.add');
  const addButtonAriaLabel =
    requestState === 'accepted'
      ? t('contacts.search.added')
      : requestState === 'pending'
        ? t('contacts.search.pending')
        : t('contacts.search.addAria', { handle: (result ? profileHandle(result) : '') ?? '' });

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = query.trim();

    if (!trimmed) {
      setResult(null);
      setStatus(t('contacts.search.emailRequired'));
      return;
    }

    setSubmitting(true);
    setStatus(t('contacts.search.searching'));
    try {
      const profile = await userApi.getPublicProfileByEmail(trimmed);
      setResult(profile);
      setStatus(t('contacts.search.found', { name: profileDisplayName(profile) }));
    } catch (error) {
      setResult(null);
      setStatus(translateError(error, 'contacts.search.notFoundGeneric'));
    } finally {
      setSubmitting(false);
    }
  }

  async function handleAddFriend() {
    if (!result) {
      return;
    }

    setAdding(true);
    setStatus(t('contacts.search.adding'));
    try {
      const addResult = await onAddFriend(result);
      const nextState: SearchState = isAcceptedFriendship(addResult.friendship) ? 'accepted' : 'pending';
      setRequestStates((current) => new Map(current).set(result.user_id, nextState));
      setStatus(nextState === 'accepted' ? t('contacts.friends.added', { name: profileDisplayName(result) }) : t('contacts.search.accepted'));
    } catch (error) {
      setStatus(translateError(error, 'contacts.search.addFailed'));
    } finally {
      setAdding(false);
    }
  }

  return (
    <section className="identifier-search-card" aria-label={t('contacts.search.aria')}>
      <form className="identifier-search-form" onSubmit={handleSubmit}>
        <TextField
          label={t('contacts.search.label')}
          hideLabel
          placeholder={t('contacts.search.placeholder')}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          leadingIcon={<Search size={17} />}
          fieldClassName="search-box identifier-field"
        />
        <Button className="compact-command" type="submit" aria-label={t('contacts.search.ariaAction')} disabled={submitting}>
          <Search size={17} />
          <span>{t('contacts.search.action')}</span>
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
          supportingText={<ProfileSupportingLines handle={profileHandle(result)} accountType={result.account_type} />}
          trailing={
            <Button
              className="text-command"
              variant="tonal"
              size="small"
              aria-label={addButtonAriaLabel}
              disabled={adding || requestState !== 'idle'}
              onClick={handleAddFriend}
            >
              {addButtonLabel}
            </Button>
          }
        />
      ) : null}
    </section>
  );
}

function ContactEntryButton({ entry, onClick }: { entry: ContactEntry; onClick?: () => void }) {
  const { t } = useI18n();
  const Icon = entry.icon;
  const disabled = !entry.available;
  const label = t(entry.labelKey);
  const helper = t(entry.helperKey);

  return (
    <ListItem
      className={`action-row${disabled ? ' action-row-disabled' : ''}`}
      ariaLabel={
        disabled
          ? t('contacts.entry.aria.unavailable', { label })
          : entry.id === 'groups'
            ? t('contacts.entry.aria.openGroups')
            : label
      }
      ariaDisabled={disabled}
      onClick={disabled ? undefined : onClick}
      leading={
        <div className={`action-icon action-${entry.accent}`}>
          <Icon size={19} />
        </div>
      }
      headline={label}
      supportingText={helper}
      trailing={disabled ? <span className="row-badge">{t('common.badge.unavailable')}</span> : <ChevronRight size={18} />}
    />
  );
}

// GroupMemberRow 用 memo 包裹：群名输入等父层重渲染时，只要 friend / selected / onToggle
// 引用不变（onToggle 由父层 useCallback 稳定），memo 短路掉该行的重渲染——避免 200 行成员
// 在每次群名 keystroke 时整体 reconcile（jsdom 下的 CPU 热点，曾致 CI 偶发超时）。
const GroupMemberRow = memo(function GroupMemberRow({
  friend,
  selected,
  onToggle,
}: {
  friend: Friend;
  selected: boolean;
  onToggle: (userId: string) => void;
}) {
  const { t } = useI18n();
  return (
    <label className="group-member-option">
      <input
        type="checkbox"
        aria-label={t('contacts.groups.selectMemberAria', { name: friend.name })}
        checked={selected}
        onChange={() => onToggle(friend.userId)}
      />
      <span>{t('contacts.groups.selectMember', { name: friend.name })}</span>
      {friend.handle ? <small>{friend.handle}</small> : null}
    </label>
  );
});

function GroupChatPanel({
  friends,
  groups,
  groupName,
  selectedMemberIds,
  status,
  error = '',
  onRetry,
  creating,
  onGroupNameChange,
  onToggleMember,
  onSelectAll,
  onCreate,
  onRefresh,
  onOpenGroup,
}: {
  friends: Friend[];
  groups: Group[];
  groupName: string;
  selectedMemberIds: Set<string>;
  status: string;
  error?: string;
  onRetry?: () => void;
  creating: boolean;
  onGroupNameChange: (value: string) => void;
  onToggleMember: (userId: string) => void;
  onSelectAll: () => void;
  onCreate: () => void;
  onRefresh: () => void;
  onOpenGroup: (group: Group) => void;
}) {
  const { t } = useI18n();
  return (
    <section className="group-workspace" aria-label={t('contacts.groups.title')}>
      <div className="panel-heading">
        <h2>{t('contacts.groups.title')}</h2>
        <Button className="text-command" variant="tonal" size="small" onClick={onRefresh}>
          {t('contacts.groups.refresh')}
        </Button>
      </div>
      {error ? (
        <ErrorState
          title={t('contacts.groups.errorTitle')}
          description={error}
          retryLabel={t('contacts.action.retry')}
          onRetry={onRetry}
        />
      ) : (
        <p className="inline-status" role="status">
          {status}
        </p>
      )}
      <section className="group-actions" aria-label={t('contacts.groups.createTitle')}>
        <div className="group-create-row">
          <TextField
            label={t('contacts.groups.name')}
            value={groupName}
            placeholder={t('contacts.groups.name')}
            onChange={(event) => onGroupNameChange(event.target.value)}
          />
          <Button className="compact-command" type="button" onClick={onCreate} disabled={creating}>
            <UsersRound size={17} />
            <span>{creating ? t('contacts.groups.creating') : t('contacts.groups.create')}</span>
          </Button>
        </div>
        <div className="group-create-toolbar">
          <Button className="text-command" variant="tonal" size="small" type="button" onClick={onSelectAll} disabled={friends.length === 0}>
            <Check size={15} />
            <span>{t('contacts.groups.selectAll')}</span>
          </Button>
          <span>{t('contacts.groups.selectedCount', { count: selectedMemberIds.size })}</span>
        </div>
        <div className="group-select-list" aria-label={t('contacts.groups.selectMembers')}>
          {friends.length === 0 ? <p className="empty-state">{t('contacts.groups.noFriends')}</p> : null}
          {friends.map((friend) => (
            <GroupMemberRow
              key={friend.userId}
              friend={friend}
              selected={selectedMemberIds.has(friend.userId)}
              onToggle={onToggleMember}
            />
          ))}
        </div>
      </section>
      <Card className="list-card" aria-label={t('contacts.groups.listAria')}>
        {groups.length === 0 && !error && status !== t('contacts.groups.loading') ? (
          <p className="empty-state">{t('contacts.groups.empty')}</p>
        ) : null}
        {groups.map((group) => (
          <ListItem
            className="group-row"
            key={group.group_id}
            onClick={() => onOpenGroup(group)}
            ariaLabel={t('contacts.groups.openAria', { name: group.name })}
            leading={<Avatar label={avatarText(group.name)} color="green" />}
            headline={group.name}
            supportingText={group.description || t('contacts.groups.helper')}
            trailing={<ChevronRight size={18} />}
          />
        ))}
      </Card>
    </section>
  );
}

function FriendRequestsPanel({
  incomingRequests,
  outgoingRequests,
  status,
  decidingRequestId,
  onRefresh,
  onAccept,
  onReject,
}: {
  incomingRequests: Friendship[];
  outgoingRequests: Friendship[];
  status: string;
  decidingRequestId: string | null;
  onRefresh: () => void;
  onAccept: (request: Friendship) => void;
  onReject: (request: Friendship) => void;
}) {
  const { t } = useI18n();
  return (
    <section aria-label={t('contacts.requests.title')}>
      <div className="panel-heading">
        <h2>{t('contacts.requests.title')}</h2>
        <Button className="text-command" variant="tonal" size="small" onClick={onRefresh}>
          {t('contacts.requests.refresh')}
        </Button>
      </div>
      <p className="inline-status" role="status">
        {status}
      </p>
      <Card className="list-card">
        {incomingRequests.length === 0 && outgoingRequests.length === 0 ? (
          <p className="empty-state">{t('contacts.requests.empty')}</p>
        ) : null}
        {incomingRequests.map((request) => (
          <FriendRequestRow
            key={`incoming-${request.user_id}`}
            request={request}
            direction="incoming"
            busy={decidingRequestId === request.user_id}
            onAccept={() => onAccept(request)}
            onReject={() => onReject(request)}
          />
        ))}
        {outgoingRequests.map((request) => (
          <FriendRequestRow key={`outgoing-${request.friend_id}`} request={request} direction="outgoing" busy={false} />
        ))}
      </Card>
    </section>
  );
}

function FriendRequestRow({
  request,
  direction,
  busy,
  onAccept,
  onReject,
}: {
  request: Friendship;
  direction: 'incoming' | 'outgoing';
  busy: boolean;
  onAccept?: () => void;
  onReject?: () => void;
}) {
  const { t } = useI18n();
  const profile = friendshipToUserProfile(request);
  const name = profileDisplayName(profile);
  const helper = direction === 'incoming' ? t('contacts.requests.incomingHelper') : t('contacts.requests.outgoingHelper');
  return (
    <ListItem
      className="friend-request-row"
      leading={
        <Avatar
          label={avatarText(name)}
          color={direction === 'incoming' ? 'orange' : 'blue'}
          src={profile.avatar_url}
          alt={t('common.avatarAlt', { name })}
        />
      }
      headline={name}
      supportingText={<ProfileSupportingLines handle={profileHandle(profile)} accountType={profile.account_type} helper={helper} />}
      trailing={
        direction === 'incoming' ? (
          <span className="request-actions">
            <Button
              className="text-command"
              variant="tonal"
              size="small"
              aria-label={t('contacts.requests.acceptAria', { name: profileDisplayName(profile) })}
              disabled={busy}
              onClick={onAccept}
            >
              {t('contacts.requests.accept')}
            </Button>
            <Button
              className="text-command"
              variant="tonal"
              size="small"
              aria-label={t('contacts.requests.rejectAria', { name: profileDisplayName(profile) })}
              disabled={busy}
              onClick={onReject}
            >
              {t('contacts.requests.reject')}
            </Button>
          </span>
        ) : (
          <span className="row-badge">{t('contacts.requests.outgoingHelper')}</span>
        )
      }
    />
  );
}

function FriendDirectory({
  friends,
  openingFriendId,
  onOpenFriendChat,
}: {
  friends: Friend[];
  openingFriendId: string | null;
  onOpenFriendChat: (friend: Friend) => void;
}) {
  const { t } = useI18n();
  const groups = useMemo(() => groupFriends(friends), [friends]);

  if (friends.length === 0) {
    return <p className="empty-state">{t('contacts.friends.empty')}</p>;
  }

  return (
    <>
      {groups.map(([initial, groupedFriends]) => (
        <section className="friend-group" aria-labelledby={`friend-group-${initial}`} key={initial}>
          <h2 className="section-label" id={`friend-group-${initial}`}>
            {initial}
          </h2>
          <Card className="list-card">
            {groupedFriends.map((friend) => {
              const isOpening = openingFriendId === friend.userId;
              const chatLabel = friend.name;
              return (
                <ListItem
                  className="friend-row"
                  key={friend.userId}
                  onClick={() => onOpenFriendChat(friend)}
                  ariaLabel={t('contacts.friends.chatAria', { name: chatLabel })}
                  ariaDisabled={isOpening}
                  leading={
                    <Avatar
                      label={friend.avatar}
                      color="blue"
                      src={friend.avatarUrl}
                      alt={t('common.avatarAlt', { name: friend.name })}
                    />
                  }
                  headline={friend.name}
                  supportingText={<ProfileSupportingLines handle={friend.handle} accountType={friend.accountType} />}
                  trailing={isOpening ? <span className="row-badge">{t('contacts.groups.opening')}</span> : <ChevronRight size={18} />}
                />
              );
            })}
          </Card>
        </section>
      ))}
    </>
  );
}

export function isAcceptedFriendship(friendship: Friendship) {
  return friendship.status === 'accepted' || friendship.status === 'active' || friendship.is_friend;
}

function groupFriends(directoryFriends: Friend[]) {
  const grouped = directoryFriends.reduce<Map<string, Friend[]>>((accumulator, friend) => {
    const initial = friend.initial.slice(0, 1).toUpperCase() || '#';
    const items = accumulator.get(initial) ?? [];
    accumulator.set(initial, [...items, friend]);
    return accumulator;
  }, new Map<string, Friend[]>());

  return [...grouped.entries()].sort(([left], [right]) => left.localeCompare(right));
}

function userProfileToFriend(profile: UserProfile): Friend {
  const name = profileDisplayName(profile);
  return {
    userId: profile.user_id,
    name,
    handle: profileHandle(profile),
    initial: avatarText(name).slice(0, 1),
    avatar: avatarText(name),
    avatarUrl: profile.avatar_url,
    accountType: profile.account_type,
    profile,
  };
}

function friendshipToFriend(friendship: Friendship): Friend {
  return userProfileToFriend(friendshipToUserProfile(friendship));
}

function friendToUserProfile(friend: Friend): UserProfile {
  return {
    user_id: friend.userId,
    display_name: friend.name,
    name: friend.name,
    gender: '',
    birth_date: '',
    region: '',
    account_type: friend.accountType,
    avatar_url: friend.avatarUrl,
  };
}

export function friendshipToUserProfile(friendship: Friendship): UserProfile {
  const profile = friendship.friend ?? friendship.friend_profile ?? friendship.profile ?? {};
  const userId = profile.user_id || friendship.friend_id;
  const displayName =
    firstNonEmpty(
      profile.display_name,
      profile.name,
      friendship.friend_display_name,
      friendship.friend_name,
      friendship.display_name,
      friendship.name,
    ) ?? '未知联系人';

  return {
    user_id: userId,
    email: profile.email,
    display_name: displayName,
    name: profile.name || displayName,
    gender: profile.gender ?? '',
    birth_date: profile.birth_date ?? '',
    region: profile.region ?? '',
    account_type: profile.account_type,
    avatar_media_id: profile.avatar_media_id,
    avatar_url: profile.avatar_url,
    avatar_url_expires_at: profile.avatar_url_expires_at,
    created_at: profile.created_at,
    updated_at: profile.updated_at,
  };
}

function upsertFriend(friends: Friend[], friend: Friend) {
  if (friends.some((item) => item.userId === friend.userId)) {
    return friends.map((item) => (item.userId === friend.userId ? friend : item));
  }
  return [...friends, friend];
}

function upsertFriendship(friendships: Friendship[], friendship: Friendship) {
  const key = `${friendship.user_id}:${friendship.friend_id}`;
  if (friendships.some((item) => `${item.user_id}:${item.friend_id}` === key)) {
    return friendships.map((item) => (`${item.user_id}:${item.friend_id}` === key ? friendship : item));
  }
  return [...friendships, friendship];
}

function upsertGroup(groups: Group[], group: Group) {
  if (groups.some((item) => item.group_id === group.group_id)) {
    return groups.map((item) => (item.group_id === group.group_id ? group : item));
  }
  return [group, ...groups];
}

function defaultGroupName(selectedFriends: Friend[], t: (key: string, vars?: Record<string, string | number>) => string) {
  const names = selectedFriends.slice(0, 3).map((friend) => friend.name);
  return names.length > 0
    ? t('contacts.groups.defaultName', { names: names.join(t('common.listSeparator')) })
    : t('contacts.groups.newGroup');
}

function groupCreateErrorMessage(
  error: unknown,
  t: (key: string, vars?: Record<string, string | number>) => string,
  translateError: (error: unknown, fallbackKey?: string) => string,
) {
  const message = error instanceof Error ? error.message : '';
  if (/200|limit|最多/.test(message)) {
    return t('contacts.groups.memberLimit');
  }
  return translateError(error, 'contacts.groups.createFailed');
}

function accountTypeText(
  t: (key: string, vars?: Record<string, string | number>) => string,
  accountType?: UserProfile['account_type'],
) {
  if (accountType === 'agent') {
    return t('common.accountType.agent');
  }
  if (accountType === 'admin') {
    return t('common.accountType.admin');
  }
  if (accountType === 'user') {
    return t('common.accountType.user');
  }
  // 未同步的账号类型不展示占位文案，避免用户把内部同步状态读成故障。
  return '';
}

function ProfileSupportingLines({
  handle,
  accountType,
  helper,
}: {
  handle?: string;
  accountType?: UserProfile['account_type'];
  helper?: string;
}) {
  const { t } = useI18n();
  const typeLabel = accountTypeText(t, accountType);
  return (
    <span className="friend-supporting-lines">
      <span>{handle || t('contacts.profile.empty')}</span>
      {typeLabel ? <span>{typeLabel}</span> : null}
      {helper ? <span>{helper}</span> : null}
    </span>
  );
}

export default ContactsPage;
