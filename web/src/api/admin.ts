import { createApiClient, type ApiClient } from './client';

export type AdminDashboardTotals = {
  users: number;
  conversations: number;
  messages: number;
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
};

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
  recentConversations: AdminConversation[];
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
  /** 缺省时由服务端生成，并在响应中一次性返回。 */
  password?: string;
};

export type AdminTestAccountCreateResponse = {
  user: AdminUser;
  /** 生效的登录密码，仅本次响应返回。 */
  password: string;
  /** email 已是 test 账户，本次操作为重置其密码。 */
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

export type AdminLLMProvider = {
  id: string;
  displayName: string;
  baseUrl: string;
  model: string;
  enabled: boolean;
  isDefault: boolean;
  secretName: string;
  /** Only "****<last4>" is ever returned; the full key is write-only. */
  keyMasked: string;
  createdAt?: string;
  updatedAt?: string;
};

export type AdminLLMProviderListResponse = {
  items: AdminLLMProvider[];
  activeId: string;
  runtimeDeployment: string;
  runtimeConfigMap: string;
};

export type AdminLLMProviderSaveRequest = {
  id: string;
  displayName?: string;
  baseUrl: string;
  model: string;
  enabled: boolean;
  isDefault: boolean;
  /** Empty on edit means "keep the current key". */
  apiKey?: string;
};

export type AdminLLMModelsRequest = {
  apiKey: string;
  /** Empty/undefined uses https://api.deepseek.com. */
  baseUrl?: string;
};

export type AdminLLMModelsResponse = {
  models: string[];
  defaultModel: string;
  baseUrl: string;
};

export type AdminLLMProviderSaveResponse = {
  provider: AdminLLMProvider;
  applied: boolean;
  applyMessage: string;
};

export type AdminTokenStatsGroupBy = 'provider' | 'model' | 'agent';

export type AdminTokenStatsBucket = {
  groupKey: string;
  calls: number;
  succeeded: number;
  failed: number;
  pending: number;
  promptTokens: number;
  completionTokens: number;
  cachedTokens: number;
  totalTokens: number;
  credits: string;
};

export type AdminTokenStatsResponse = {
  from: string;
  to: string;
  groupBy: AdminTokenStatsGroupBy;
  totals: AdminTokenStatsBucket;
  items: AdminTokenStatsBucket[];
};

export type AdminTokenStatsRequest = {
  from?: string;
  to?: string;
  groupBy?: AdminTokenStatsGroupBy;
  provider?: string;
  model?: string;
  agent?: string;
};

export type AdminPaymentProvider = 'creem' | 'waffo' | 'alipay';

export type AdminPaymentRouterState = {
  provider: AdminPaymentProvider | '';
  strategy: string;
  configMap: string;
  configured: boolean;
  availableProviders: AdminPaymentProvider[];
};

export type AdminPaymentRouterUpdateRequest = {
  provider: AdminPaymentProvider;
};

export type AdminApi = {
  getDashboard: () => Promise<AdminDashboard>;
  getConversationMessages: (conversationId: string) => Promise<AdminConversationMessagesResponse>;
  searchUsers: (query: string) => Promise<AdminUserSearchResponse>;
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
  listLLMProviders: () => Promise<AdminLLMProviderListResponse>;
  createLLMProvider: (request: AdminLLMProviderSaveRequest) => Promise<AdminLLMProviderSaveResponse>;
  listLLMModels: (request: AdminLLMModelsRequest) => Promise<AdminLLMModelsResponse>;
  updateLLMProvider: (id: string, request: AdminLLMProviderSaveRequest) => Promise<AdminLLMProviderSaveResponse>;
  getLLMTokenStats: (request?: AdminTokenStatsRequest) => Promise<AdminTokenStatsResponse>;
  getPaymentRouter: () => Promise<AdminPaymentRouterState>;
  updatePaymentRouter: (request: AdminPaymentRouterUpdateRequest) => Promise<AdminPaymentRouterState>;
};

export function createAdminApi(api: ApiClient = createApiClient()): AdminApi {
  const feedbackBasePath = '/admin/feedback';

  return {
    getDashboard() {
      return api.get<AdminDashboard>('/admin/dashboard');
    },
    getConversationMessages(conversationId) {
      const params = new URLSearchParams({ fromSeq: '1', limit: '200', order: 'asc' });
      return api.get<AdminConversationMessagesResponse>(
        `/admin/conversations/${encodeURIComponent(conversationId)}/messages?${params.toString()}`,
      );
    },
    searchUsers(query) {
      const params = new URLSearchParams({ query, limit: '20' });
      return api.get<AdminUserSearchResponse>(`/admin/users?${params.toString()}`);
    },
    createTestAccount(request) {
      return api.post<AdminTestAccountCreateResponse>('/admin/test-accounts', request);
    },
    getUserDetail(accountId) {
      return api.get<AdminUserDetailResponse>(`/admin/users/${encodeURIComponent(accountId)}`);
    },
    getUserFriends(accountId) {
      return api.get<AdminUserFriendsResponse>(`/admin/users/${encodeURIComponent(accountId)}/friends`);
    },
    getUserConversations(accountId) {
      return api.get<AdminUserConversationsResponse>(`/admin/users/${encodeURIComponent(accountId)}/conversations`);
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
      return api.get<AdminConfigMapListResponse>('/admin/config/configmaps');
    },
    getConfigMap(name) {
      return api.get<AdminConfigMapDetail>(`/admin/config/configmaps/${encodeURIComponent(name)}`);
    },
    listSecrets() {
      return api.get<AdminSecretListResponse>('/admin/config/secrets');
    },
    getSecret(name) {
      return api.get<AdminSecretDetail>(`/admin/config/secrets/${encodeURIComponent(name)}`);
    },
    listLLMProviders() {
      return api.get<AdminLLMProviderListResponse>('/admin/llm/providers');
    },
    createLLMProvider(request) {
      return api.post<AdminLLMProviderSaveResponse>('/admin/llm/providers', request);
    },
    listLLMModels(request) {
      return api.post<AdminLLMModelsResponse>('/admin/llm/providers/models', request);
    },
    updateLLMProvider(id, request) {
      return api.put<AdminLLMProviderSaveResponse>(`/admin/llm/providers/${encodeURIComponent(id)}`, request);
    },
    getLLMTokenStats(request = {}) {
      const params = new URLSearchParams();
      if (request.from) params.set('from', request.from);
      if (request.to) params.set('to', request.to);
      if (request.groupBy) params.set('groupBy', request.groupBy);
      if (request.provider) params.set('provider', request.provider);
      if (request.model) params.set('model', request.model);
      if (request.agent) params.set('agent', request.agent);
      const query = params.toString();
      return api.get<AdminTokenStatsResponse>(`/admin/llm/token-stats${query ? `?${query}` : ''}`);
    },
    getPaymentRouter() {
      return api.get<AdminPaymentRouterState>('/admin/payment/router');
    },
    updatePaymentRouter(request) {
      return api.put<AdminPaymentRouterState>('/admin/payment/router', request);
    },
  };
}
