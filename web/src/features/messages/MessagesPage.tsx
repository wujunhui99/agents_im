import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createContactsApi } from '../../api/contacts';
import type { Group, GroupMember } from '../../api/groups';
import { createGroupsApi } from '../../api/groups';
import { createMediaApi } from '../../api/media';
import { createMessageApi } from '../../api/messages';
import { createUserApi } from '../../api/user';
import { createMessageWebSocketClient } from '../../api/websocketClient';
import { useI18n } from '../../i18n';
import { uploadFileToMedia } from '../../utils/mediaTransfer';
import { UNKNOWN_CONTACT_LABEL } from '../../utils/profileDisplay';
import type { AttachmentKind, MentionTarget, MessagesPageProps } from './types';
import { FALLBACK_CONTENT_TYPE, FILE_MAX_BYTES, IMAGE_MAX_BYTES } from './types';
import { buildAtMessageContent } from './utils/atMessage';
import { ChatWindow } from './components/ChatWindow';
import { ConversationList } from './components/ConversationList';
import { GroupManagementPanel } from './components/GroupManagementPanel';
import {
  appendMessage,
  confirmSentMessage,
  createPendingMessage,
  markConversationRead,
  sendErrorMessage,
  sendMessageWithApi,
  updateMessage,
  upsertLiveServerMessage,
  upsertStartedConversation,
} from './utils/conversationReducers';
import {
  canUseNativeWebSocket,
  conversationHasInFlightSend,
  conversationStateToView,
  draftPeerId,
  groupToConversation,
  hydrateConversationTitles,
  hydrateGroupConversationMembers,
  isSingleConversationWithPeer,
  loadAcceptedFriendProfileMap,
  loadConversation,
  mergeLoadedConversations,
  userProfileToDraftConversation,
} from './utils/conversationUtils';
import type { UserProfile } from '../../api/user';
import { groupMemberDisplayNameMap } from './utils/groupUtils';
import { defaultDownloadMedia, isAllowedMessageImageType, readImageDimensions, uploadFilename } from './utils/mediaUtils';
import { maxReadableSeq } from './utils/messageOrdering';
import { conversationBelongsToCurrentUser, serverMessageToChatMessage, webSocketEventToServerMessage } from './utils/serverMessageParser';

export function MessagesPage({
  currentUserId,
  messageApi: messageApiProp,
  mediaApi: mediaApiProp,
  downloadMedia = defaultDownloadMedia,
  contactsApi: contactsApiProp,
  groupsApi: groupsApiProp,
  userApi: userApiProp,
  webSocketUrl = '/ws',
  webSocketToken,
  webSocketFactory,
  onAuthFailure,
  startChatSignal = 0,
  pendingChatProfile = null,
  pendingGroup = null,
  onPendingChatConsumed,
  onPendingGroupConsumed,
  pendingConversationId = null,
  onPendingConversationConsumed,
  onConversationChange,
}: MessagesPageProps) {
  const { t, translateError } = useI18n();
  const messageApi = useMemo(() => messageApiProp ?? createMessageApi(), [messageApiProp]);
  const mediaApi = useMemo(() => mediaApiProp ?? createMediaApi(), [mediaApiProp]);
  const contactsApi = useMemo(() => contactsApiProp ?? createContactsApi(), [contactsApiProp]);
  const groupsApi = useMemo(() => groupsApiProp ?? createGroupsApi(), [groupsApiProp]);
  const userApi = useMemo(() => userApiProp ?? createUserApi(), [userApiProp]);

  const [items, setItems] = useState<ReturnType<typeof mergeLoadedConversations>>([]);
  const [status, setStatus] = useState(() => t('messages.status.loading'));
  // 首次列表加载是否已成功结束；空态只在「确实没有会话」时展示。
  const [initialLoadSettled, setInitialLoadSettled] = useState(false);
  const [initialLoadFailed, setInitialLoadFailed] = useState(false);
  const [selectedConversationId, setSelectedConversationId] = useState<string | null>(null);
  const [showStartChat, setShowStartChat] = useState(false);
  const [uploadingConversationId, setUploadingConversationId] = useState<string | null>(null);
  const [groupManagementConversationId, setGroupManagementConversationId] = useState<string | null>(null);
  const readSyncsInFlight = useRef<Set<string>>(new Set());
  const reconnectingRef = useRef(false);

  const selectedConversation = items.find((c) => c.id === selectedConversationId) ?? null;
  const selectedConversationSending =
    Boolean(selectedConversation && uploadingConversationId === selectedConversation.id) ||
    Boolean(selectedConversation && conversationHasInFlightSend(selectedConversation));

  // ── Load conversations on mount ─────────────────────────────────────────
  useEffect(() => {
    let cancelled = false;
    async function run() {
      setStatus(t('messages.status.loading'));
      try {
        const response = await messageApi.getConversationSeqs([]);
        const states = response.states ?? response.conversations ?? response.seqs ?? [];
        const previews = states.map((s) => conversationStateToView(s, currentUserId, s.lastMessage ? [s.lastMessage] : []));
        const needsFriendProfiles = previews.some(
          (c) => c.chatType === 'single' && c.receiverId && c.title === UNKNOWN_CONTACT_LABEL,
        );
        const conversationsPromise = Promise.all(states.map((s) => loadConversation(s, currentUserId, messageApi, groupsApi)));
        const friendProfilesPromise = needsFriendProfiles
          ? loadAcceptedFriendProfileMap(contactsApi)
          : Promise.resolve(new Map<string, UserProfile>());

        if (!cancelled) {
          setItems((current) => mergeLoadedConversations(current, previews));
          setStatus(previews.length > 0 ? t('messages.status.loadedSyncing', { count: previews.length }) : t('messages.status.empty'));
        }

        void friendProfilesPromise.then((friendProfiles) => {
          if (!cancelled && friendProfiles.size > 0) {
            setItems((current) => hydrateConversationTitles(current, friendProfiles));
          }
        });

        const [conversations, friendProfiles] = await Promise.all([conversationsPromise, friendProfilesPromise]);
        if (!cancelled) {
          setItems((current) => mergeLoadedConversations(current, hydrateConversationTitles(conversations, friendProfiles)));
          setStatus(conversations.length > 0 ? t('messages.status.loaded', { count: conversations.length }) : t('messages.status.empty'));
          setInitialLoadSettled(true);
        }
      } catch (error) {
        if (!cancelled) {
          setStatus(translateError(error, 'messages.status.loadFailed'));
          setInitialLoadFailed(true);
          setInitialLoadSettled(true);
        }
      }
    }
    void run();
    return () => { cancelled = true; };
  }, [currentUserId, messageApi, contactsApi, groupsApi]);

  // ── WebSocket connection ────────────────────────────────────────────────
  useEffect(() => {
    if (!webSocketUrl || (!webSocketToken && !webSocketFactory) || (!webSocketFactory && !canUseNativeWebSocket())) {
      return;
    }
    const client = createMessageWebSocketClient({
      url: webSocketUrl,
      token: webSocketToken,
      webSocketFactory,
      // 二进制协议默认开启；VITE_WS_BINARY=false 可在不回滚服务端的情况下
      // 让本客户端退回 JSON 文本帧（服务端仍兼容）。
      binary: import.meta.env.VITE_WS_BINARY !== 'false',
      reconnect: true,
      onAuthFailure,
      onEvent: (event) => {
        const message = webSocketEventToServerMessage(event);
        if (!message || !conversationBelongsToCurrentUser(message, currentUserId)) return;
        setItems((current) => upsertLiveServerMessage(current, serverMessageToChatMessage(message, currentUserId)));
        setStatus(t('messages.status.newMessage'));
      },
      onClose: () => {
        setStatus((current) => (current === t('messages.status.newMessage') ? current : t('messages.status.wsClosed')));
      },
      onReconnecting: (_attempt, delayMs) => {
        reconnectingRef.current = true;
        setStatus(t('messages.status.reconnecting', { seconds: Math.round(delayMs / 1000) }));
      },
      onOpen: () => {
        if (!reconnectingRef.current) {
          return;
        }
        reconnectingRef.current = false;
        setStatus(t('messages.status.reconnected'));
      },
    });
    client.connect();
    return () => client.close(1000, 'messages page unmounted');
  }, [currentUserId, onAuthFailure, webSocketUrl, webSocketToken, webSocketFactory]);

  // ── Pending chat/group signals ──────────────────────────────────────────
  useEffect(() => {
    if (startChatSignal > 0) { setShowStartChat(true); setSelectedConversationId(null); }
  }, [startChatSignal]);

  useEffect(() => {
    if (!pendingChatProfile) return;
    handleStartChat(pendingChatProfile);
    onPendingChatConsumed?.();
  }, [pendingChatProfile, onPendingChatConsumed]);

  useEffect(() => {
    if (!pendingGroup) return;
    void handleOpenGroup(pendingGroup);
    onPendingGroupConsumed?.();
  }, [pendingGroup, onPendingGroupConsumed]);

  // ── External conversation open (WebMCP tools) ───────────────────────────
  useEffect(() => {
    if (!pendingConversationId) return;
    setSelectedConversationId(pendingConversationId);
    setShowStartChat(false);
    onPendingConversationConsumed?.();
  }, [pendingConversationId, onPendingConversationConsumed]);

  useEffect(() => {
    onConversationChange?.(selectedConversationId);
  }, [onConversationChange, selectedConversationId]);

  // ── Draft → loaded conversation promotion ───────────────────────────────
  useEffect(() => {
    if (!selectedConversationId?.startsWith('draft-single:')) return;
    const peerId = draftPeerId(selectedConversationId);
    const loaded = items.find((c) => c.id !== selectedConversationId && isSingleConversationWithPeer(c, peerId));
    if (loaded) setSelectedConversationId(loaded.id);
  }, [items, selectedConversationId]);

  // ── Mark incoming messages read ─────────────────────────────────────────
  useEffect(() => {
    if (!selectedConversation) return;
    const visibleMaxSeq = maxReadableSeq(selectedConversation.messages.filter((m) => m.direction === 'incoming'));
    if (visibleMaxSeq === undefined || visibleMaxSeq <= (selectedConversation.hasReadSeq ?? 0)) return;
    const syncKey = `${selectedConversation.id}:${visibleMaxSeq}`;
    if (readSyncsInFlight.current.has(syncKey)) return;
    readSyncsInFlight.current.add(syncKey);
    void messageApi
      .markRead(selectedConversation.id, { hasReadSeq: visibleMaxSeq })
      .then((response) => {
        const confirmedReadSeq = response.hasReadSeq ?? visibleMaxSeq;
        setItems((current) => markConversationRead(current, selectedConversation.id, confirmedReadSeq));
      })
      .catch((error) => { setStatus(translateError(error, 'messages.status.readFailed')); })
      .finally(() => { readSyncsInFlight.current.delete(syncKey); });
  }, [messageApi, selectedConversation]);

  // ── Event handlers ──────────────────────────────────────────────────────
  function handleStartChat(profile: Parameters<typeof userProfileToDraftConversation>[0]) {
    const draft = userProfileToDraftConversation(profile);
    const existing = items.find((c) => c.chatType === 'single' && c.receiverId === profile.user_id);
    setItems((current) => upsertStartedConversation(current, existing?.id, draft));
    setSelectedConversationId(existing?.id ?? draft.id);
    setShowStartChat(false);
    setStatus(t('messages.status.openedChat', { name: draft.title }));
  }

  async function handleOpenGroup(group: Group) {
    const draft = groupToConversation(group);
    setItems((current) => upsertStartedConversation(current, undefined, draft));
    setSelectedConversationId(draft.id);
    setShowStartChat(false);
    setStatus(t('messages.status.openedGroupChat', { name: group.name }));
    try {
      const result = await groupsApi.listMembers(group.group_id);
      const displayNames = groupMemberDisplayNameMap(result.members ?? []);
      setItems((current) => hydrateGroupConversationMembers(current, group, displayNames));
    } catch (error) {
      setStatus(translateError(error, 'messages.status.loadMembersFailed'));
    }
  }

  function handleSend(content: string, mentions: MentionTarget[] = []) {
    if (!selectedConversation) return;
    if (conversationHasInFlightSend(selectedConversation)) { setStatus(t('messages.status.sendingPrevious')); return; }
    // 群聊里选了 @ 成员 → 发 `at` 消息（content 为 {text, atUserList, ...} JSON），否则纯文本。
    const messageInput =
      selectedConversation.chatType === 'group' && mentions.length > 0
        ? { contentType: 'at' as const, content: buildAtMessageContent(content, mentions) }
        : { contentType: 'text' as const, content };
    const pending = createPendingMessage(selectedConversation, messageInput, currentUserId);
    setItems((current) => appendMessage(current, selectedConversation.id, pending));
    void Promise.resolve()
      .then(() => sendMessageWithApi(messageApi, pending))
      .then((sent) => {
        setItems((current) => confirmSentMessage(current, selectedConversation.id, pending.id, sent));
        setSelectedConversationId(sent.conversationId);
      })
      .catch((error) => {
        setStatus(sendErrorMessage(error, selectedConversation.chatType));
        setItems((current) => updateMessage(current, selectedConversation.id, pending.id, { ...pending, status: 'failed' }));
      });
  }

  const handleGroupManagementUpdated = useCallback((group: Group, members: GroupMember[]) => {
    setItems((current) => hydrateGroupConversationMembers(current, group, members));
  }, []);

  async function handleSendAttachment(file: File, kind: AttachmentKind) {
    if (!selectedConversation) return;
    if (conversationHasInFlightSend(selectedConversation) || uploadingConversationId === selectedConversation.id) {
      setStatus(t('messages.status.sendingPrevious'));
      return;
    }
    if (kind === 'image' && !isAllowedMessageImageType(file.type)) {
      setStatus(t('messages.status.imageType'));
      return;
    }
    const limit = kind === 'image' ? IMAGE_MAX_BYTES : FILE_MAX_BYTES;
    if (file.size > limit) {
      setStatus(kind === 'image' ? t('messages.status.imageTooLarge') : t('messages.status.fileTooLarge'));
      return;
    }

    const conversationAtStart = selectedConversation;
    const filename = uploadFilename(file, kind);
    const contentType = file.type || FALLBACK_CONTENT_TYPE;
    let pendingMessage: ReturnType<typeof createPendingMessage> | null = null;

    setUploadingConversationId(conversationAtStart.id);
    setStatus(kind === 'image' ? t('messages.status.uploadingImage') : t('messages.status.uploadingFile'));

    try {
      const dimensions = kind === 'image' ? await readImageDimensions(file) : undefined;
      const uploaded = await uploadFileToMedia({
        file,
        purpose: kind === 'image' ? 'message_image' : 'message_file',
        mediaApi,
        filename,
        contentType,
        ...(dimensions ?? {}),
      });
      const content =
        kind === 'image'
          ? JSON.stringify({ mediaId: uploaded.mediaId, filename, sizeBytes: file.size, contentType, ...(dimensions ?? {}) })
          : JSON.stringify({ mediaId: uploaded.mediaId, filename, sizeBytes: file.size, contentType });

      const nextPending = createPendingMessage(conversationAtStart, { contentType: kind, content }, currentUserId);
      pendingMessage = nextPending;
      setItems((current) => appendMessage(current, conversationAtStart.id, nextPending));

      const sent = await sendMessageWithApi(messageApi, nextPending);
      setItems((current) => confirmSentMessage(current, conversationAtStart.id, nextPending.id, sent));
      setSelectedConversationId(sent.conversationId);
      setStatus(kind === 'image' ? t('messages.status.imageSent') : t('messages.status.fileSent'));
    } catch (error) {
      setStatus(translateError(error, 'messages.status.attachmentFailed'));
      if (pendingMessage) {
        const failed = pendingMessage;
        setItems((current) => updateMessage(current, conversationAtStart.id, failed.id, { ...failed, status: 'failed' }));
      }
    } finally {
      setUploadingConversationId((current) => (current === conversationAtStart.id ? null : current));
    }
  }

  // ── Render ──────────────────────────────────────────────────────────────
  if (selectedConversation && groupManagementConversationId === selectedConversation.id) {
    return (
      <GroupManagementPanel
        currentUserId={currentUserId}
        conversation={selectedConversation}
        groupsApi={groupsApi}
        onBack={() => setGroupManagementConversationId(null)}
        onStatus={setStatus}
        onGroupUpdated={handleGroupManagementUpdated}
      />
    );
  }

  if (selectedConversation) {
    return (
      <ChatWindow
        conversation={selectedConversation}
        onBack={() => { setGroupManagementConversationId(null); setSelectedConversationId(null); }}
        onOpenGroupManagement={
          selectedConversation.chatType === 'group' && selectedConversation.groupId
            ? () => setGroupManagementConversationId(selectedConversation.id)
            : undefined
        }
        onSend={handleSend}
        onSendAttachment={handleSendAttachment}
        mediaApi={mediaApi}
        downloadMedia={downloadMedia}
        onStatus={setStatus}
        status={status}
        sending={selectedConversationSending}
        currentUserId={currentUserId}
      />
    );
  }

  return (
    <ConversationList
      conversations={items}
      status={status}
      userApi={userApi}
      showStartChat={showStartChat}
      onOpenStartChat={() => setShowStartChat(true)}
      onCloseStartChat={() => setShowStartChat(false)}
      onStartChat={handleStartChat}
      onSelect={(id) => setSelectedConversationId(id)}
      emptyStateReady={initialLoadSettled && !initialLoadFailed}
    />
  );
}
