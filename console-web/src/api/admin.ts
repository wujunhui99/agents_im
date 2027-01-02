import { createApiClient, type ApiClient } from './client';

export type AdminDashboardTotals = {
  users: number;
  conversations: number;
  messages: number;
};

export type AdminDailyNewHumanUsers = {
  /** Calendar day in Asia/Shanghai, YYYY-MM-DD. */
  date: string;
  count: number;
};

export type AdminActivationStage = {
  key: string;
  count: number;
};

export type AdminActivationChannel = {
  signupOrigin?: string;
  utmSource?: string;
  utmMedium?: string;
  utmCampaign?: string;
  signups: number;
  ownsAgent: number;
  firstMessage: number;
  mailboxClaimed: number;
  firstInboundEmail: number;
  activated: number;
};

export type AdminActivationFunnel = {
  windowDays: number;
  since: string;
  stages: AdminActivationStage[];
  channels: AdminActivationChannel[];
};

export type AdminMessage = {
  serverMsgId: string;
  clientMsgId: string;
  conversationId: string;
  seq: number;
  senderId: string;
  receiverId?: string;
  groupId?: string;
  chatType: string;
  contentType: string;
  content: string;
  messageOrigin: 'human' | 'ai' | 'system' | string;
  agentAccountId?: string;
  triggerServerMsgId?: string;
  agentRunId?: string;
  allowRecursiveTrigger?: boolean;
  sendTime: number;
  createdAt: number;
};

export type AdminConversation = {
  conversationId: string;
  maxSeq: number;
  hasReadSeq?: number;
  unreadCount?: number;
  maxSeqTime?: number;
  lastMessage?: AdminMessage;
};

export type AdminUser = {
  userId: string;
  accountId?: string;
  email: string;
  displayName: string;
  name: string;
  gender: string;
  birthDate: string;
  region: string;
  accountType: 'user' | 'agent' | 'admin' | string;
  avatarMediaId?: string;
  avatarUrl?: string;
  createdAt?: string;
  updatedAt?: string;
  /** First-touch signup attribution; empty/omitted means unknown. */
  signupOrigin?: string;
  utmSource?: string;
  utmMedium?: string;
  utmCampaign?: string;
  utmContent?: string;
  utmTerm?: string;
  referrer?: string;
  /** Explicit internal/test marker; excluded from activation metrics. */
  internal?: boolean;
};

/** Granular account types exposed by the admin Users view filter. */
export type AdminAccountType = 'user' | 'agent' | 'admin' | 'test';

export type AdminFriend = {
  userId: string;
  friendId: string;
  status: string;
  isFriend: boolean;
  friend?: AdminUser;
  createdAt: string;
  updatedAt: string;
};

export type AdminDashboard = {
  totals: AdminDashboardTotals;
  dailyNewHumanUsers: AdminDailyNewHumanUsers[];
  recentConversations: AdminConversation[];
  activationFunnel?: AdminActivationFunnel;
};

export type AdminConversationMessagesResponse = {
  conversationId: string;
  messages: AdminMessage[];
  isEnd: boolean;
  nextSeq: number;
};

export type AdminUserSearchResponse = {
  users: AdminUser[];
};

export type AdminUserDetailResponse = {
  user: AdminUser;
};

export type AdminTestAccountCreateRequest = {
  email: string;
  displayName?: string;
};

export type AdminTestAccountCreateResponse = {
  user: AdminUser;
  /** email 已是 test 账户，本次直接返回已有账户。 */
  alreadyExisted: boolean;
};

export type AdminUserFriendsResponse = {
  friends: AdminFriend[];
};

export type AdminUserConversationsResponse = {
  conversations: AdminConversation[];
};

export type AdminFeedback = {
  feedbackId: string;
  userId: string;
  category: string;
  status: string;
  title: string;
  content: string;
  contact?: string;
  pageUrl?: string;
  userAgent?: string;
  clientMeta?: Record<string, unknown>;
  adminNote?: string;
  createdAt: string;
  updatedAt: string;
};

export type AdminFeedbackListRequest = {
  status?: string;
  limit?: number;
  offset?: number;
};

export type AdminFeedbackListResponse = {
  items: AdminFeedback[];
};

export type AdminFeedbackDetailResponse = {
  feedback: AdminFeedback;
};

export type AdminFeedbackUpdateRequest = {
  status: string;
  adminNote?: string;
};

export type AdminConfigMapSummary = {
  name: string;
  key_count: number;
  created_at: string;
};

export type AdminConfigMapListResponse = {
  items: AdminConfigMapSummary[];
};

export type AdminConfigMapKey = {
  key: string;
  value: string;
  masked: boolean;
  length: number;
};

export type AdminConfigMapDetail = {
  name: string;
  namespace: string;
  created_at: string;
  data: AdminConfigMapKey[];
};

export type AdminSecretSummary = {
  name: string;
  type: string;
  key_count: number;
  created_at: string;
};

export type AdminSecretListResponse = {
  items: AdminSecretSummary[];
};

export type AdminSecretKey = {
  key: string;
  length: number;
  masked: string;
};

export type AdminSecretDetail = {
  name: string;
  namespace: string;
  type: string;
  created_at: string;
  keys: AdminSecretKey[];
};

export type AdminApi = {
  getDashboard: (days?: number) => Promise<AdminDashboard>;
  getConversationMessages: (conversationId: string) => Promise<AdminConversationMessagesResponse>;
  searchUsers: (query: string, accountType?: AdminAccountType | '') => Promise<AdminUserSearchResponse>;
  createTestAccount: (request: AdminTestAccountCreateRequest) => Promise<AdminTestAccountCreateResponse>;
  getUserDetail: (accountId: string) => Promise<AdminUserDetailResponse>;
  getUserFriends: (accountId: string) => Promise<AdminUserFriendsResponse>;
  getUserConversations: (accountId: string) => Promise<AdminUserConversationsResponse>;
  listFeedback: (request?: AdminFeedbackListRequest) => Promise<AdminFeedbackListResponse>;
  getFeedback: (feedbackId: string) => Promise<AdminFeedbackDetailResponse>;
  updateFeedback: (feedbackId: string, request: AdminFeedbackUpdateRequest) => Promise<AdminFeedbackDetailResponse>;
  listConfigMaps: () => Promise<AdminConfigMapListResponse>;
  getConfigMap: (name: string) => Promise<AdminConfigMapDetail>;
  listSecrets: () => Promise<AdminSecretListResponse>;
  getSecret: (name: string) => Promise<AdminSecretDetail>;
};

export function createAdminApi(api: ApiClient = createApiClient()): AdminApi {
  const feedbackBasePath = '/c/admin/feedback';

  return {
    getDashboard(days?: number) {
      const query = days && days > 0 ? `?days=${encodeURIComponent(String(days))}` : '';
      return api.get<AdminDashboard>(`/c/admin/dashboard${query}`);
    },
    getConversationMessages(conversationId) {
      const params = new URLSearchParams({ fromSeq: '1', limit: '200', order: 'asc' });
      return api.get<AdminConversationMessagesResponse>(
        `/c/admin/conversations/${encodeURIComponent(conversationId)}/messages?${params.toString()}`,
      );
    },
    searchUsers(query, accountType) {
      const params = new URLSearchParams({ query, limit: '20' });
      if (accountType) {
        params.set('accountType', accountType);
      }
      return api.get<AdminUserSearchResponse>(`/c/admin/users?${params.toString()}`);
    },
    createTestAccount(request) {
      return api.post<AdminTestAccountCreateResponse>('/c/admin/test-accounts', request);
    },
    getUserDetail(accountId) {
      return api.get<AdminUserDetailResponse>(`/c/admin/users/${encodeURIComponent(accountId)}`);
    },
    getUserFriends(accountId) {
      return api.get<AdminUserFriendsResponse>(`/c/admin/users/${encodeURIComponent(accountId)}/friends`);
    },
    getUserConversations(accountId) {
      return api.get<AdminUserConversationsResponse>(`/c/admin/users/${encodeURIComponent(accountId)}/conversations`);
    },
    listFeedback(request = {}) {
      const params = new URLSearchParams();
      if (request.status) params.set('status', request.status);
      if (request.limit !== undefined) params.set('limit', String(request.limit));
      if (request.offset !== undefined) params.set('offset', String(request.offset));
      const query = params.toString();
      return api.get<AdminFeedbackListResponse>(`${feedbackBasePath}${query ? `?${query}` : ''}`);
    },
    getFeedback(feedbackId) {
      return api.get<AdminFeedbackDetailResponse>(`${feedbackBasePath}/${encodeURIComponent(feedbackId)}`);
    },
    updateFeedback(feedbackId, request) {
      return api.patch<AdminFeedbackDetailResponse>(`${feedbackBasePath}/${encodeURIComponent(feedbackId)}`, request);
    },
    listConfigMaps() {
      return api.get<AdminConfigMapListResponse>('/c/admin/config/configmaps');
    },
    getConfigMap(name) {
      return api.get<AdminConfigMapDetail>(`/c/admin/config/configmaps/${encodeURIComponent(name)}`);
    },
    listSecrets() {
      return api.get<AdminSecretListResponse>('/c/admin/config/secrets');
    },
    getSecret(name) {
      return api.get<AdminSecretDetail>(`/c/admin/config/secrets/${encodeURIComponent(name)}`);
    },
  };
}
