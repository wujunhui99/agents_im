import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { MessageCircle } from 'lucide-react';
import { createContactsApi } from '../../api/contacts';
import type { Group, GroupMember } from '../../api/groups';
import { createGroupsApi } from '../../api/groups';
import { createMediaApi } from '../../api/media';
import { createMessageApi } from '../../api/messages';
import { createUserApi } from '../../api/user';
import { createMessageWebSocketClient } from '../../api/websocketClient';
import { EmptyState } from '../../components/ui/ErrorState';
import { useI18n } from '../../i18n';
import { uploadFileToMedia } from '../../utils/mediaTransfer';
import { UNKNOWN_CONTACT_LABEL } from '../../utils/profileDisplay';
import { useMediaQuery } from '../../utils/useMediaQuery';
import type { AttachmentKind, MentionTarget, MessagesPageProps } from './types';
import { FALLBACK_CONTENT_TYPE, FILE_MAX_BYTES, IMAGE_MAX_BYTES } from './types';
import { buildAtMessageContent } from './utils/atMessage';
import { ChatWindow, type DraftRestore } from './components/ChatWindow';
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
  applyGroupMetadata,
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
import type { ChatMessage } from '../../models/messages';
import { groupMemberDisplayNameMap } from './utils/groupUtils';
import { defaultDownloadMedia, isAllowedMessageImageType, readImageDimensions, uploadFilename } from './utils/mediaUtils';
import { maxReadableSeq } from './utils/messageOrdering';
import {
  conversationBelongsToCurrentUser,
  serverMessageToChatMessage,
  webSocketEventToServerMessage,
} from './utils/serverMessageParser';

type LoadState = 'loading' | 'ready' | 'error';
const STATUS_TTL_MS = 3000;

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
  conversationId: conversationIdProp,
  onConversationSelect,
  onOpenMoments,
  workspaceSwitcher,
}: MessagesPageProps & {
  conversationId?: string | null;
  onConversationSelect?: (conversationId: string | null) => void;
  onOpenMoments?: () => void;
  workspaceSwitcher?: ReactNode;
}) {
  const { t, translateError } = useI18n();
  const twoPane = useMediaQuery('(min-width: 768px)');
  const messageApi = useMemo(() => messageApiProp ?? createMessageApi(), [messageApiProp]);
  const mediaApi = useMemo(() => mediaApiProp ?? createMediaApi(), [mediaApiProp]);
  const contactsApi = useMemo(() => contactsApiProp ?? createContactsApi(), [contactsApiProp]);
  const groupsApi = useMemo(() => groupsApiProp ?? createGroupsApi(), [groupsApiProp]);
  const userApi = useMemo(() => userApiProp ?? createUserApi(), [userApiProp]);

  const [items, setItems] = useState<ReturnType<typeof mergeLoadedConversations>>([]);
  const [loadState, setLoadState] = useState<LoadState>('loading');
  const [loadError, setLoadError] = useState('');
  const [retryNonce, setRetryNonce] = useState(0);
  const [internalSelectedId, setInternalSelectedId] = useState<string | null>(null);
  const [showStartChat, setShowStartChat] = useState(false);
  const [uploadingConversationId, setUploadingConversationId] = useState<string | null>(null);
  const [groupManagementConversationId, setGroupManagementConversationId] = useState<string | null>(null);
  const [query, setQuery] = useState('');
  const [draftRestore, setDraftRestore] = useState<DraftRestore | null>(null);
  const [status, setStatusState] = useState('');
  const statusTimer = useRef<number | null>(null);
  const readSyncsInFlight = useRef<Set<string>>(new Set());
  const reconnectingRef = useRef(false);
  const deepLinkAttemptRef = useRef<string | null>(null);

  const selectedConversationId =
    conversationIdProp !== undefined ? conversationIdProp : internalSelectedId;
  const selectConversation = useCallback(
    (nextId: string | null) => {
      if (conversationIdProp === undefined) {
        setInternalSelectedId(nextId);
      }
      onConversationSelect?.(nextId);
    },
    [conversationIdProp, onConversationSelect],
  );

  const selectedConversation = items.find((c) => c.id === selectedConversationId) ?? null;
  const selectedConversationSending =
    Boolean(selectedConversation && uploadingConversationId === selectedConversation.id) ||
    Boolean(selectedConversation && conversationHasInFlightSend(selectedConversation));

  // Transient page status: success/connection notices disappear after 3s and
  // never become part of the permanent page body.
  const setStatus = useCallback((message: string) => {
    if (statusTimer.current !== null) {
      window.clearTimeout(statusTimer.current);
      statusTimer.current = null;
    }
    setStatusState(message);
    if (message) {
      statusTimer.current = window.setTimeout(() => {
        statusTimer.current = null;
        setStatusState('');
      }, STATUS_TTL_MS);
    }
  }, []);

  useEffect(
    () => () => {
      if (statusTimer.current !== null) {
        window.clearTimeout(statusTimer.current);
      }
    },
    [],
  );

  // ── Load conversations ──────────────────────────────────────────────────
  useEffect(() => {
    let cancelled = false;
    async function run() {
      setLoadState('loading');
      setLoadError('');
      try {
        const response = await messageApi.getConversationSeqs([]);
        const states = response.states ?? response.conversations ?? response.seqs ?? [];
        const previews = states.map((s) =>
          conversationStateToView(s, currentUserId, s.lastMessage ? [s.lastMessage] : []),
        );
        const needsFriendProfiles = previews.some(
          (c) => c.chatType === 'single' && c.receiverId && c.title === UNKNOWN_CONTACT_LABEL,
        );
        const conversationsPromise = Promise.all(
          states.map((s) => loadConversation(s, currentUserId, messageApi, groupsApi)),
        );
        const friendProfilesPromise = needsFriendProfiles
          ? loadAcceptedFriendProfileMap(contactsApi)
          : Promise.resolve(new Map<string, UserProfile>());

        if (!cancelled) {
          setItems((current) => mergeLoadedConversations(current, previews));
          if (previews.length > 0) {
            setStatus(t('messages.status.loadedSyncing', { count: previews.length }));
          }
        }

        void friendProfilesPromise.then((friendProfiles) => {
          if (!cancelled && friendProfiles.size > 0) {
            setItems((current) => hydrateConversationTitles(current, friendProfiles));
          }
        });

        const [conversations, friendProfiles] = await Promise.all([conversationsPromise, friendProfilesPromise]);
        if (!cancelled) {
          setItems((current) =>
            mergeLoadedConversations(current, hydrateConversationTitles(conversations, friendProfiles)),
          );
          setLoadState('ready');
          if (conversations.length > 0) {
            setStatus(t('messages.status.loaded', { count: conversations.length }));
          }
        }
      } catch (error) {
        if (!cancelled) {
          setLoadError(translateError(error, 'messages.status.loadFailed'));
          setLoadState('error');
        }
      }
    }
    void run();
    return () => {
      cancelled = true;
    };
  }, [contactsApi, currentUserId, groupsApi, messageApi, retryNonce, setStatus, t, translateError]);

  // Deep link / refresh on /messages/:id: the conversation may not be in the
  // seq list yet, so pull its history directly and hydrate the title.
  useEffect(() => {
    if (!selectedConversationId || loadState !== 'ready') {
      return;
    }
    if (items.some((c) => c.id === selectedConversationId)) {
      return;
    }
    if (deepLinkAttemptRef.current === selectedConversationId) {
      return;
    }
    deepLinkAttemptRef.current = selectedConversationId;
    let cancelled = false;
    void (async () => {
      try {
        const pulled = await messageApi.pullMessages(selectedConversationId, {
          fromSeq: 1,
          limit: 50,
          order: 'asc',
        });
        if (cancelled) return;
        let conversation = conversationStateToView(
          {
            conversationId: selectedConversationId,
            maxSeq: maxReadableSeq(
              pulled.messages.map((message) => serverMessageToChatMessage(message, currentUserId)),
            ) ?? 0,
            hasReadSeq: 0,
            unreadCount: 0,
            maxSeqTime: pulled.messages[pulled.messages.length - 1]?.sendTime,
          },
          currentUserId,
          pulled.messages,
        );
        if (conversation.chatType === 'single') {
          const profiles = await loadAcceptedFriendProfileMap(contactsApi);
          conversation = hydrateConversationTitles([conversation], profiles)[0];
        } else if (conversation.groupId) {
          try {
            const [group, members] = await Promise.all([
              groupsApi.getGroup(conversation.groupId),
              groupsApi.listMembers(conversation.groupId),
            ]);
            conversation = applyGroupMetadata(conversation, group, members.members ?? []);
          } catch {
            // Keep the generic group title; history is still readable.
          }
        }
        if (!cancelled) {
          setItems((current) => mergeLoadedConversations(current, [conversation]));
        }
      } catch (error) {
        if (!cancelled) {
          setStatus(translateError(error, 'messages.status.loadFailed'));
          selectConversation(null);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [contactsApi, currentUserId, groupsApi, items, loadState, messageApi, selectConversation, selectedConversationId, setStatus, translateError]);

  // ── WebSocket connection ────────────────────────────────────────────────
  useEffect(() => {
    if (!webSocketUrl || (!webSocketToken && !webSocketFactory) || (!webSocketFactory && !canUseNativeWebSocket())) {
      return;
    }
    const client = createMessageWebSocketClient({
      url: webSocketUrl,
      token: webSocketToken,
      webSocketFactory,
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
        setStatus(t('messages.status.wsClosed'));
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
  }, [currentUserId, onAuthFailure, setStatus, webSocketFactory, webSocketToken, webSocketUrl]);

  // ── Pending chat/group signals ──────────────────────────────────────────
  useEffect(() => {
    if (startChatSignal > 0) {
      setShowStartChat(true);
      selectConversation(null);
    }
  }, [selectConversation, startChatSignal]);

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

  useEffect(() => {
    if (!pendingConversationId) return;
    selectConversation(pendingConversationId);
    setShowStartChat(false);
    onPendingConversationConsumed?.();
  }, [onPendingConversationConsumed, pendingConversationId, selectConversation]);

  useEffect(() => {
    onConversationChange?.(selectedConversationId);
  }, [onConversationChange, selectedConversationId]);

  // ── Draft → loaded conversation promotion ───────────────────────────────
  useEffect(() => {
    if (!selectedConversationId?.startsWith('draft-single:')) return;
    const peerId = draftPeerId(selectedConversationId);
    const loaded = items.find((c) => c.id !== selectedConversationId && isSingleConversationWithPeer(c, peerId));
    if (loaded) selectConversation(loaded.id);
  }, [items, selectConversation, selectedConversationId]);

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
      .catch((error) => {
        setStatus(translateError(error, 'messages.status.readFailed'));
      })
      .finally(() => {
        readSyncsInFlight.current.delete(syncKey);
      });
  }, [messageApi, selectedConversation, setStatus, translateError]);

  // ── Event handlers ──────────────────────────────────────────────────────
  function handleStartChat(profile: Parameters<typeof userProfileToDraftConversation>[0]) {
    const draft = userProfileToDraftConversation(profile);
    const existing = items.find((c) => c.chatType === 'single' && c.receiverId === profile.user_id);
    setItems((current) => upsertStartedConversation(current, existing?.id, draft));
    selectConversation(existing?.id ?? draft.id);
    setShowStartChat(false);
    setStatus(t('messages.status.openedChat', { name: draft.title }));
  }

  async function handleOpenGroup(group: Group) {
    const draft = groupToConversation(group);
    setItems((current) => upsertStartedConversation(current, undefined, draft));
    selectConversation(draft.id);
    setShowStartChat(false);
    setStatus(t('messages.status.openedGroupChat', { name: group.name }));
    try {
      const result = await groupsApi.listMembers(group.group_id);
      const displayNames = groupMemberDisplayNameMap(result.members ?? [], t('messages.chat.senderFallback'));
      setItems((current) => hydrateGroupConversationMembers(current, group, displayNames));
    } catch (error) {
      setStatus(translateError(error, 'messages.status.loadMembersFailed'));
    }
  }

  function handleSend(content: string, mentions: MentionTarget[] = []) {
    if (!selectedConversation) return;
    if (conversationHasInFlightSend(selectedConversation)) {
      setStatus(t('messages.status.sendingPrevious'));
      return;
    }
    const messageInput =
      selectedConversation.chatType === 'group' && mentions.length > 0
        ? { contentType: 'at' as const, content: buildAtMessageContent(content, mentions) }
        : { contentType: 'text' as const, content };
    const pending = createPendingMessage(selectedConversation, messageInput, currentUserId);
    const conversationAtStart = selectedConversation;
    setItems((current) => appendMessage(current, conversationAtStart.id, pending));
    setDraftRestore(null);
    void Promise.resolve()
      .then(() => sendMessageWithApi(messageApi, pending))
      .then((sent) => {
        setItems((current) => confirmSentMessage(current, conversationAtStart.id, pending.id, sent));
        selectConversation(sent.conversationId);
      })
      .catch((error) => {
        setStatus(`${sendErrorMessage(error, conversationAtStart.chatType)} · ${t('messages.chat.draftRestored')}`);
        setItems((current) =>
          updateMessage(current, conversationAtStart.id, pending.id, { ...pending, status: 'failed' }),
        );
        setDraftRestore({ key: Date.now(), text: content });
      });
  }

  function handleRetryMessage(message: ChatMessage) {
    if (!selectedConversation || message.status !== 'failed') return;
    const retried: ChatMessage = { ...message, status: 'sending' };
    const conversationId = selectedConversation.id;
    setItems((current) => updateMessage(current, conversationId, message.id, retried));
    void Promise.resolve()
      .then(() => sendMessageWithApi(messageApi, retried))
      .then((sent) => {
        setItems((current) => confirmSentMessage(current, conversationId, retried.id, sent));
        selectConversation(sent.conversationId);
      })
      .catch((error) => {
        setStatus(sendErrorMessage(error, selectedConversation.chatType));
        setItems((current) =>
          updateMessage(current, conversationId, retried.id, { ...retried, status: 'failed' }),
        );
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
      selectConversation(sent.conversationId);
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

  const normalizedQuery = query.trim().toLowerCase();
  const filteredItems = useMemo(() => {
    if (!normalizedQuery) {
      return items;
    }
    return items.filter(
      (conversation) =>
        conversation.title.toLowerCase().includes(normalizedQuery) ||
        conversation.preview.toLowerCase().includes(normalizedQuery),
    );
  }, [items, normalizedQuery]);

  // ── Render ──────────────────────────────────────────────────────────────
  return (
    <div
      className="messages-layout"
      data-conversation-open={selectedConversationId ? 'true' : 'false'}
      data-group-management={groupManagementConversationId ? 'true' : 'false'}
    >
      {(!selectedConversationId || twoPane) ? (
      <div className="messages-list-pane">
        <ConversationList
          conversations={filteredItems}
          status={selectedConversationId ? '' : status}
          userApi={userApi}
          showStartChat={showStartChat}
          onOpenStartChat={() => setShowStartChat(true)}
          onCloseStartChat={() => setShowStartChat(false)}
          onStartChat={handleStartChat}
          onSelect={selectConversation}
          emptyStateReady={loadState === 'ready'}
          query={query}
          onQueryChange={setQuery}
          error={loadState === 'error' ? loadError : ''}
          retrying={loadState === 'loading' && retryNonce > 0}
          onRetry={() => setRetryNonce((value) => value + 1)}
          workspaceSwitcher={workspaceSwitcher}
          onOpenMoments={onOpenMoments}
        />
      </div>
      ) : null}
      {(!twoPane && !selectedConversationId) ? null : (
      <div className="messages-detail-pane">
        {selectedConversation && groupManagementConversationId === selectedConversation.id ? (
          <GroupManagementPanel
            currentUserId={currentUserId}
            conversation={selectedConversation}
            groupsApi={groupsApi}
            onBack={() => setGroupManagementConversationId(null)}
            onStatus={setStatus}
            onGroupUpdated={handleGroupManagementUpdated}
          />
        ) : selectedConversation ? (
          <ChatWindow
            conversation={selectedConversation}
            onBack={() => {
              setGroupManagementConversationId(null);
              selectConversation(null);
            }}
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
            onRetryMessage={handleRetryMessage}
            draftRestore={draftRestore}
          />
        ) : (
          <div className="messages-detail-empty">
            <EmptyState
              icon={<MessageCircle size={26} />}
              title={t('messages.chat.selectConversation')}
              description={t('messages.chat.selectConversationHint')}
            />
          </div>
        )}
      </div>
      )}
    </div>
  );
}
