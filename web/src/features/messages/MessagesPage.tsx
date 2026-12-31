import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Bot, MessageCircle, RefreshCw, UserRound } from 'lucide-react';
import {
  agentDisplayName,
  createAgentMessageApi,
  createPairedAgentApi,
  type MailAgent,
  type PairedAgentApi,
} from '../../api/agents';
import { createContactsApi } from '../../api/contacts';
import type { Group, GroupMember } from '../../api/groups';
import { createGroupsApi } from '../../api/groups';
import { createMediaApi } from '../../api/media';
import { createMessageApi, type ServerMessage } from '../../api/messages';
import { createUserApi } from '../../api/user';
import { createMessageWebSocketClient } from '../../api/websocketClient';
import { Button } from '../../components/ui/Button';
import { EmptyState, ErrorState } from '../../components/ui/ErrorState';
import { useI18n } from '../../i18n';
import { uploadFileToMedia } from '../../utils/mediaTransfer';
import { UNKNOWN_CONTACT_LABEL, avatarText } from '../../utils/profileDisplay';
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
import type { ChatMessage, Conversation } from '../../models/messages';
import { groupMemberDisplayNameMap } from './utils/groupUtils';
import { defaultDownloadMedia, isAllowedMessageImageType, readImageDimensions, uploadFilename } from './utils/mediaUtils';
import { maxReadableSeq } from './utils/messageOrdering';
import {
  conversationBelongsToCurrentUser,
  serverMessageToChatMessage,
  webSocketEventToServerMessage,
} from './utils/serverMessageParser';

type LoadState = 'loading' | 'ready' | 'error';
type ChatMode = 'human' | 'agent';
type AgentPairingState = 'idle' | 'loading' | 'ready' | 'empty' | 'error';
const STATUS_TTL_MS = 3000;
const AGENT_POLL_MS = 5000;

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
  workspaceSwitcher,
  pairedAgentApi: pairedAgentApiProp,
  agentMessageApi: agentMessageApiProp,
}: MessagesPageProps & {
  conversationId?: string | null;
  onConversationSelect?: (conversationId: string | null) => void;
  workspaceSwitcher?: ReactNode;
}) {
  const { t, translateError } = useI18n();
  const twoPane = useMediaQuery('(min-width: 768px)');
  const messageApi = useMemo(() => messageApiProp ?? createMessageApi(), [messageApiProp]);
  const mediaApi = useMemo(() => mediaApiProp ?? createMediaApi(), [mediaApiProp]);
  const contactsApi = useMemo(() => contactsApiProp ?? createContactsApi(), [contactsApiProp]);
  const groupsApi = useMemo(() => groupsApiProp ?? createGroupsApi(), [groupsApiProp]);
  const userApi = useMemo(() => userApiProp ?? createUserApi(), [userApiProp]);
  const pairedAgentApi: PairedAgentApi = useMemo(
    () => pairedAgentApiProp ?? createPairedAgentApi(),
    [pairedAgentApiProp],
  );
  const agentMessageApi = useMemo(
    () => agentMessageApiProp ?? createAgentMessageApi(),
    [agentMessageApiProp],
  );

  const [items, setItems] = useState<ReturnType<typeof mergeLoadedConversations>>([]);
  const [agentItems, setAgentItems] = useState<ReturnType<typeof mergeLoadedConversations>>([]);
  const [loadState, setLoadState] = useState<LoadState>('loading');
  const [loadError, setLoadError] = useState('');
  const [retryNonce, setRetryNonce] = useState(0);
  const [agentLoadState, setAgentLoadState] = useState<LoadState>('loading');
  const [agentLoadError, setAgentLoadError] = useState('');
  const [agentRetryNonce, setAgentRetryNonce] = useState(0);
  const [mode, setMode] = useState<ChatMode>('human');
  const [pairingState, setPairingState] = useState<AgentPairingState>('idle');
  const [pairedAgent, setPairedAgent] = useState<MailAgent | null>(null);
  const [pairingError, setPairingError] = useState('');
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
  const pairingRequestRef = useRef(0);
  const modeRef = useRef<ChatMode>('human');

  const activeItems = mode === 'human' ? items : agentItems;
  const activeMessageApi = mode === 'human' ? messageApi : agentMessageApi;
  const activeUserId = mode === 'agent' ? pairedAgent?.agent_id ?? '' : currentUserId;
  const activeLoadState = mode === 'human' ? loadState : agentLoadState;
  const activeLoadError = mode === 'human' ? loadError : agentLoadError;
  const activeRetrying =
    mode === 'human'
      ? loadState === 'loading' && retryNonce > 0
      : agentLoadState === 'loading' && agentRetryNonce > 0;
  const updateItemsFor = useCallback(
    (forMode: ChatMode, updater: (current: Conversation[]) => Conversation[]) => {
      if (forMode === 'human') {
        setItems(updater);
      } else {
        setAgentItems(updater);
      }
    },
    [],
  );
  modeRef.current = mode;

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

  const selectedConversation = activeItems.find((c) => c.id === selectedConversationId) ?? null;
  const selectedConversationSending =
    Boolean(selectedConversation && uploadingConversationId === selectedConversation.id) ||
    Boolean(selectedConversation && conversationHasInFlightSend(selectedConversation));

  const loadPairedAgents = useCallback(async () => {
    const requestId = pairingRequestRef.current + 1;
    pairingRequestRef.current = requestId;
    setPairingState('loading');
    setPairingError('');
    try {
      const agent = await pairedAgentApi.getPairedAgent();
      if (requestId !== pairingRequestRef.current) return;
      setPairedAgent(agent);
      setPairingState(agent ? 'ready' : 'empty');
    } catch (error) {
      if (requestId !== pairingRequestRef.current) return;
      setPairedAgent(null);
      setPairingError(translateError(error, 'messages.agent.loadFailed'));
      setPairingState('error');
    }
  }, [pairedAgentApi, translateError]);

  const switchMode = useCallback(
    (nextMode: ChatMode) => {
      if (nextMode === mode) return;
      setShowStartChat(false);
      setGroupManagementConversationId(null);
      setStatus('');
      selectConversation(null);
      setMode(nextMode);
      if (nextMode === 'agent' && pairingState !== 'ready') {
        void loadPairedAgents();
      }
    },
    [loadPairedAgents, mode, pairingState, selectConversation],
  );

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
      pairingRequestRef.current += 1;
    },
    [],
  );

  // ── Load conversations ──────────────────────────────────────────────────
  useEffect(() => {
    if (mode !== 'human') {
      return;
    }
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
  }, [contactsApi, currentUserId, groupsApi, messageApi, mode, retryNonce, setStatus, t, translateError]);

  // ── Agent mode: paired Agent conversations (polling instead of WS) ──────
  useEffect(() => {
    if (mode !== 'agent' || pairingState !== 'ready' || !pairedAgent) {
      return;
    }
    const agentId = pairedAgent.agent_id;
    let cancelled = false;
    setAgentLoadState('loading');
    setAgentLoadError('');
    void (async () => {
      try {
        const response = await agentMessageApi.getConversationSeqs([]);
        if (cancelled) return;
        const states = response.states ?? response.conversations ?? response.seqs ?? [];
        const previews = states.map((state) =>
          agentConversationWithTitle(
            conversationStateToView(state, agentId, state.lastMessage ? [state.lastMessage] : []),
          ),
        );
        setAgentItems((current) => mergeLoadedConversations(current, previews));
        setAgentLoadState('ready');
      } catch (error) {
        if (cancelled) return;
        setAgentLoadError(translateError(error, 'messages.status.loadFailed'));
        setAgentLoadState('error');
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [agentMessageApi, agentRetryNonce, mode, pairedAgent, pairingState, translateError]);

  // Opening an Agent conversation always pulls its history from
  // GET /agent/messages/conversations/:id/messages and merges it into the list.
  useEffect(() => {
    if (mode !== 'agent' || pairingState !== 'ready' || !pairedAgent || !selectedConversationId) {
      return;
    }
    if (!isServerConversationId(selectedConversationId)) {
      return;
    }
    const agentId = pairedAgent.agent_id;
    let cancelled = false;
    void (async () => {
      try {
        const pulled = await agentMessageApi.pullMessages(selectedConversationId, {
          fromSeq: 1,
          limit: 50,
          order: 'asc',
        });
        if (cancelled) return;
        setAgentItems((current) =>
          mergeAgentConversationMessages(current, selectedConversationId, agentId, pulled.messages ?? []),
        );
      } catch (error) {
        if (!cancelled) {
          setStatus(translateError(error, 'messages.status.loadFailed'));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [agentMessageApi, mode, pairedAgent, pairingState, selectedConversationId, setStatus, translateError]);

  // Poll the paired Agent's conversations/messages while Agent mode is open.
  useEffect(() => {
    if (mode !== 'agent' || pairingState !== 'ready' || !pairedAgent) {
      return;
    }
    const agentId = pairedAgent.agent_id;
    let cancelled = false;
    let inFlight = false;
    async function refresh() {
      if (cancelled || inFlight) return;
      inFlight = true;
      try {
        const response = await agentMessageApi.getConversationSeqs([]);
        if (cancelled) return;
        const states = response.states ?? response.conversations ?? response.seqs ?? [];
        const previews = states.map((state) =>
          agentConversationWithTitle(
            conversationStateToView(state, agentId, state.lastMessage ? [state.lastMessage] : []),
          ),
        );
        setAgentItems((current) => mergeLoadedConversations(current, previews));
        if (selectedConversationId && isServerConversationId(selectedConversationId)) {
          const pulled = await agentMessageApi.pullMessages(selectedConversationId, {
            fromSeq: 1,
            limit: 50,
            order: 'asc',
          });
          if (!cancelled) {
            setAgentItems((current) =>
              mergeAgentConversationMessages(current, selectedConversationId, agentId, pulled.messages ?? []),
            );
          }
        }
      } catch {
        // Background polling stays silent; initial load and retry surface errors.
      } finally {
        inFlight = false;
      }
    }
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
      void refresh();
    }, AGENT_POLL_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [agentMessageApi, mode, pairedAgent, pairingState, selectedConversationId]);

  // Deep link / refresh on /messages/:id: the conversation may not be in the
  // seq list yet, so pull its history directly and hydrate the title.
  useEffect(() => {
    if (mode !== 'human') {
      return;
    }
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
  }, [contactsApi, currentUserId, groupsApi, items, loadState, messageApi, mode, selectConversation, selectedConversationId, setStatus, translateError]);

  // ── WebSocket connection ────────────────────────────────────────────────
  useEffect(() => {
    if (mode !== 'human') {
      return;
    }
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
  }, [currentUserId, mode, onAuthFailure, setStatus, webSocketFactory, webSocketToken, webSocketUrl]);

  // ── Pending chat/group signals ──────────────────────────────────────────
  useEffect(() => {
    if (startChatSignal > 0) {
      setMode('human');
      setShowStartChat(true);
      selectConversation(null);
    }
  }, [selectConversation, startChatSignal]);

  useEffect(() => {
    if (!pendingChatProfile) return;
    setMode('human');
    handleStartChat(pendingChatProfile);
    onPendingChatConsumed?.();
  }, [pendingChatProfile, onPendingChatConsumed]);

  useEffect(() => {
    if (!pendingGroup) return;
    setMode('human');
    void handleOpenGroup(pendingGroup);
    onPendingGroupConsumed?.();
  }, [pendingGroup, onPendingGroupConsumed]);

  useEffect(() => {
    if (!pendingConversationId) return;
    setMode('human');
    selectConversation(pendingConversationId);
    setShowStartChat(false);
    onPendingConversationConsumed?.();
  }, [onPendingConversationConsumed, pendingConversationId, selectConversation]);

  useEffect(() => {
    onConversationChange?.(selectedConversationId);
  }, [onConversationChange, selectedConversationId]);

  // ── Draft → loaded conversation promotion ───────────────────────────────
  useEffect(() => {
    if (mode !== 'human') return;
    if (!selectedConversationId?.startsWith('draft-single:')) return;
    const peerId = draftPeerId(selectedConversationId);
    const loaded = items.find((c) => c.id !== selectedConversationId && isSingleConversationWithPeer(c, peerId));
    if (loaded) selectConversation(loaded.id);
  }, [items, mode, selectConversation, selectedConversationId]);

  // ── Mark incoming messages read ─────────────────────────────────────────
  useEffect(() => {
    if (!selectedConversation) return;
    if (mode === 'agent' && (pairingState !== 'ready' || !pairedAgent)) return;
    const visibleMaxSeq = maxReadableSeq(selectedConversation.messages.filter((m) => m.direction === 'incoming'));
    if (visibleMaxSeq === undefined || visibleMaxSeq <= (selectedConversation.hasReadSeq ?? 0)) return;
    const syncKey = `${selectedConversation.id}:${visibleMaxSeq}`;
    if (readSyncsInFlight.current.has(syncKey)) return;
    readSyncsInFlight.current.add(syncKey);
    const syncMode = mode;
    void activeMessageApi
      .markRead(selectedConversation.id, { hasReadSeq: visibleMaxSeq })
      .then((response) => {
        const confirmedReadSeq = response.hasReadSeq ?? visibleMaxSeq;
        updateItemsFor(syncMode, (current) => markConversationRead(current, selectedConversation.id, confirmedReadSeq));
      })
      .catch((error) => {
        setStatus(translateError(error, 'messages.status.readFailed'));
      })
      .finally(() => {
        readSyncsInFlight.current.delete(syncKey);
      });
  }, [activeMessageApi, mode, pairedAgent, pairingState, selectedConversation, setStatus, translateError, updateItemsFor]);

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
    if (mode === 'agent' && (pairingState !== 'ready' || !pairedAgent || !activeUserId)) return;
    if (conversationHasInFlightSend(selectedConversation)) {
      setStatus(t('messages.status.sendingPrevious'));
      return;
    }
    const messageInput =
      selectedConversation.chatType === 'group' && mentions.length > 0
        ? { contentType: 'at' as const, content: buildAtMessageContent(content, mentions) }
        : { contentType: 'text' as const, content };
    const sendMode = mode;
    const sendApi = activeMessageApi;
    const pending = createPendingMessage(selectedConversation, messageInput, activeUserId);
    const conversationAtStart = selectedConversation;
    updateItemsFor(sendMode, (current) => appendMessage(current, conversationAtStart.id, pending));
    setDraftRestore(null);
    void Promise.resolve()
      .then(() => sendMessageWithApi(sendApi, pending))
      .then((sent) => {
        updateItemsFor(sendMode, (current) => confirmSentMessage(current, conversationAtStart.id, pending.id, sent));
        if (modeRef.current === sendMode) {
          selectConversation(sent.conversationId);
        }
      })
      .catch((error) => {
        setStatus(`${sendErrorMessage(error, conversationAtStart.chatType)} · ${t('messages.chat.draftRestored')}`);
        updateItemsFor(sendMode, (current) =>
          updateMessage(current, conversationAtStart.id, pending.id, { ...pending, status: 'failed' }),
        );
        setDraftRestore({ key: Date.now(), text: content });
      });
  }

  function handleRetryMessage(message: ChatMessage) {
    if (!selectedConversation || message.status !== 'failed') return;
    if (mode === 'agent' && (pairingState !== 'ready' || !pairedAgent || !activeUserId)) return;
    const retried: ChatMessage = { ...message, status: 'sending' };
    const conversationId = selectedConversation.id;
    const sendMode = mode;
    const sendApi = activeMessageApi;
    updateItemsFor(sendMode, (current) => updateMessage(current, conversationId, message.id, retried));
    void Promise.resolve()
      .then(() => sendMessageWithApi(sendApi, retried))
      .then((sent) => {
        updateItemsFor(sendMode, (current) => confirmSentMessage(current, conversationId, retried.id, sent));
        if (modeRef.current === sendMode) {
          selectConversation(sent.conversationId);
        }
      })
      .catch((error) => {
        setStatus(sendErrorMessage(error, selectedConversation.chatType));
        updateItemsFor(sendMode, (current) =>
          updateMessage(current, conversationId, retried.id, { ...retried, status: 'failed' }),
        );
      });
  }

  const handleGroupManagementUpdated = useCallback((group: Group, members: GroupMember[]) => {
    setItems((current) => hydrateGroupConversationMembers(current, group, members));
  }, []);

  async function handleSendAttachment(file: File, kind: AttachmentKind) {
    if (!selectedConversation) return;
    if (mode === 'agent' && (pairingState !== 'ready' || !pairedAgent || !activeUserId)) return;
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
    const sendMode = mode;
    const sendApi = activeMessageApi;
    const senderId = activeUserId;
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

      const nextPending = createPendingMessage(conversationAtStart, { contentType: kind, content }, senderId);
      pendingMessage = nextPending;
      updateItemsFor(sendMode, (current) => appendMessage(current, conversationAtStart.id, nextPending));

      const sent = await sendMessageWithApi(sendApi, nextPending);
      updateItemsFor(sendMode, (current) => confirmSentMessage(current, conversationAtStart.id, nextPending.id, sent));
      if (modeRef.current === sendMode) {
        selectConversation(sent.conversationId);
      }
      setStatus(kind === 'image' ? t('messages.status.imageSent') : t('messages.status.fileSent'));
    } catch (error) {
      setStatus(translateError(error, 'messages.status.attachmentFailed'));
      if (pendingMessage) {
        const failed = pendingMessage;
        updateItemsFor(sendMode, (current) => updateMessage(current, conversationAtStart.id, failed.id, { ...failed, status: 'failed' }));
      }
    } finally {
      setUploadingConversationId((current) => (current === conversationAtStart.id ? null : current));
    }
  }

  const normalizedQuery = query.trim().toLowerCase();
  const filteredItems = useMemo(() => {
    if (!normalizedQuery) {
      return activeItems;
    }
    return activeItems.filter(
      (conversation) =>
        conversation.title.toLowerCase().includes(normalizedQuery) ||
        conversation.preview.toLowerCase().includes(normalizedQuery),
    );
  }, [activeItems, normalizedQuery]);

  // ── Render ──────────────────────────────────────────────────────────────
  const agentMode = mode === 'agent';
  const agentPairingBlocked = agentMode && (pairingState !== 'ready' || !pairedAgent);
  let agentPairingStateNode: ReactNode;
  if (pairingState === 'error') {
    agentPairingStateNode = (
      <ErrorState
        title={t('messages.agent.loadFailed')}
        description={pairingError}
        retryLabel={t('messages.agent.retry')}
        onRetry={() => {
          void loadPairedAgents();
        }}
      />
    );
  } else if (pairingState === 'empty') {
    agentPairingStateNode = (
      <EmptyState
        icon={<Bot size={26} />}
        title={t('messages.agent.unpairedTitle')}
        description={t('messages.agent.unpairedHint')}
        action={
          <Button
            variant="tonal"
            onClick={() => {
              void loadPairedAgents();
            }}
          >
            <RefreshCw size={16} aria-hidden="true" />
            <span>{t('messages.agent.retry')}</span>
          </Button>
        }
      />
    );
  } else {
    agentPairingStateNode = (
      <div className="state-block agent-pairing-loading" role="status">
        <span className="state-block-icon" aria-hidden="true">
          <Bot size={26} />
        </span>
        <strong className="state-block-title">{t('messages.agent.loading')}</strong>
      </div>
    );
  }

  return (
    <div className="messages-shell" data-chat-mode={mode}>
      <div className="messages-mode-bar">
        <img
          className="messages-mode-emblem"
          src="/brand/im-glyph.svg"
          alt=""
          width={38}
          height={38}
          decoding="async"
        />
        <div className="chat-mode-switch" role="group" aria-label={t('messages.mode.aria')}>
          <button
            type="button"
            className={`chat-mode-option${mode === 'human' ? ' active' : ''}`}
            aria-pressed={mode === 'human'}
            onClick={() => switchMode('human')}
          >
            <UserRound size={15} aria-hidden="true" />
            <span>{t('messages.mode.human')}</span>
          </button>
          <button
            type="button"
            className={`chat-mode-option${mode === 'agent' ? ' active' : ''}`}
            aria-pressed={mode === 'agent'}
            aria-describedby={pairingState === 'empty' ? 'chat-agent-unavailable-note' : undefined}
            onClick={() => switchMode('agent')}
            data-testid="chat-mode-agent"
          >
            <Bot size={15} aria-hidden="true" />
            <span>{t('messages.mode.agent')}</span>
          </button>
        </div>
        {agentMode && pairedAgent ? (
          <span className="messages-mode-agent" title={pairedAgent.agent_id}>
            <span className="messages-mode-agent-dot" aria-hidden="true" />
            <span>{t('messages.mode.agentLabel', { name: agentDisplayName(pairedAgent) })}</span>
          </span>
        ) : null}
        {agentMode && pairingState === 'empty' ? (
          <span id="chat-agent-unavailable-note" className="messages-mode-note" role="status">
            {t('messages.agent.unavailable')}
          </span>
        ) : null}
        {agentMode && pairedAgent ? (
          <button
            type="button"
            className="messages-mode-refresh"
            aria-label={t('messages.agent.refresh')}
            title={t('messages.agent.refresh')}
            onClick={() => setAgentRetryNonce((value) => value + 1)}
          >
            <RefreshCw size={15} aria-hidden="true" />
          </button>
        ) : null}
      </div>
      <div
        className="messages-layout"
        data-conversation-open={selectedConversationId ? 'true' : 'false'}
        data-group-management={groupManagementConversationId ? 'true' : 'false'}
      >
        {(!selectedConversationId || twoPane) ? (
        <div className="messages-list-pane">
          {agentPairingBlocked ? (
            <div className="conversation-list-page page-stack agent-pairing-state">
              {agentPairingStateNode}
            </div>
          ) : (
            <ConversationList
              conversations={filteredItems}
              status={selectedConversationId ? '' : status}
              userApi={userApi}
              showStartChat={agentMode ? false : showStartChat}
              onOpenStartChat={() => setShowStartChat(true)}
              onCloseStartChat={() => setShowStartChat(false)}
              onStartChat={handleStartChat}
              onSelect={selectConversation}
              agentMode={agentMode}
              emptyStateReady={activeLoadState === 'ready'}
              query={query}
              onQueryChange={setQuery}
              error={activeLoadState === 'error' ? activeLoadError : ''}
              retrying={activeRetrying}
              onRetry={() => {
                if (agentMode) {
                  setAgentRetryNonce((value) => value + 1);
                } else {
                  setRetryNonce((value) => value + 1);
                }
              }}
              workspaceSwitcher={agentMode ? undefined : workspaceSwitcher}
            />
          )}
        </div>
        ) : null}
        {(!twoPane && !selectedConversationId) ? null : (
        <div className="messages-detail-pane">
          {selectedConversation && !agentMode && groupManagementConversationId === selectedConversation.id ? (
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
                !agentMode && selectedConversation.chatType === 'group' && selectedConversation.groupId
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
              currentUserId={activeUserId}
              agentMode={agentMode}
              onRetryMessage={handleRetryMessage}
              draftRestore={draftRestore}
            />
          ) : agentPairingBlocked ? (
            <div className="messages-detail-empty" />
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
    </div>
  );
}

function isServerConversationId(conversationId: string) {
  return conversationId.startsWith('single:') || conversationId.startsWith('group:');
}

function agentConversationWithTitle(conversation: Conversation): Conversation {
  if (conversation.chatType !== 'single' || !conversation.receiverId) return conversation;
  if (conversation.title !== UNKNOWN_CONTACT_LABEL) return conversation;
  const title = conversation.receiverId;
  return { ...conversation, title, avatar: avatarText(title) };
}

function mergeAgentConversationMessages(
  current: Conversation[],
  conversationId: string,
  agentId: string,
  messages: ServerMessage[],
): Conversation[] {
  const existing = current.find((conversation) => conversation.id === conversationId);
  const lastMessage = messages[messages.length - 1];
  const highestSeq = messages.reduce(
    (max, message) =>
      Math.max(max, typeof message.seq === 'number' && message.seq > 0 ? message.seq : 0),
    existing?.maxSeq ?? 0,
  );
  let loaded = agentConversationWithTitle(
    conversationStateToView(
      {
        conversationId,
        maxSeq: highestSeq,
        hasReadSeq: existing?.hasReadSeq ?? 0,
        unreadCount: existing?.unread ?? 0,
        maxSeqTime: lastMessage?.sendTime ?? existing?.lastMessageAt,
        lastMessage,
      },
      agentId,
      messages,
    ),
  );
  if (existing) {
    loaded = {
      ...loaded,
      title: existing.title,
      avatar: existing.avatar,
      avatarUrl: existing.avatarUrl,
    };
  }
  return mergeLoadedConversations(current, [loaded]);
}
