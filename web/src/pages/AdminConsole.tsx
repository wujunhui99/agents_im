import { useEffect, useMemo, useRef, useState, type FormEvent, type RefObject } from 'react';
import { Copy, Database, Filter, Inbox, KeyRound, MessageSquareText, RefreshCw, Search, Settings2, ShieldAlert, Users, MessageCircle } from 'lucide-react';
import {
  createAdminApi,
  type AdminApi,
  type AdminConversation,
  type AdminConversationMessagesResponse,
  type AdminConfigMapDetail,
  type AdminConfigMapSummary,
  type AdminDashboard,
  type AdminFeedback,
  type AdminLLMProvider,
  type AdminLLMProviderSaveResponse,
  type AdminPaymentProvider,
  type AdminPaymentRouterState,
  type AdminSecretDetail,
  type AdminSecretSummary,
  type AdminTestAccountCreateResponse,
  type AdminUser,
  type AdminUserConversationsResponse,
  type AdminUserDetailResponse,
  type AdminUserFriendsResponse,
  type AdminUserSearchResponse,
  type AdminTokenStatsGroupBy,
  type AdminTokenStatsResponse,
} from '../api/admin';
import {
  createMediaApi,
  type MediaApi,
} from '../api/media';
import { getLocale, useI18n, type TFunction } from '../i18n';

type AdminView = 'dashboard' | 'conversation' | 'users' | 'feedback' | 'config' | 'llm' | 'payment' | 'tokens';

type FeedbackAttachment = {
  mediaId: string;
  filename: string;
  sizeBytes?: number;
  contentType?: string;
};

type AdminLLMForm = {
  id: string;
  displayName: string;
  baseUrl: string;
  model: string;
  enabled: boolean;
  isDefault: boolean;
  apiKey: string;
};

type AdminConsoleProps = {
  adminApi?: AdminApi;
  mediaApi?: MediaApi;
  /** 已登录管理员邮箱；仅用于侧栏账号展示。 */
  adminEmail?: string;
};

const navItems: Array<{ key: AdminView; labelKey: string }> = [
  { key: 'dashboard', labelKey: 'admin.nav.dashboard' },
  { key: 'conversation', labelKey: 'admin.nav.conversation' },
  { key: 'users', labelKey: 'admin.nav.users' },
  { key: 'feedback', labelKey: 'admin.nav.feedback' },
  { key: 'config', labelKey: 'admin.nav.config' },
  { key: 'llm', labelKey: 'admin.nav.llm' },
  { key: 'payment', labelKey: 'admin.nav.paymentRouter' },
  { key: 'tokens', labelKey: 'admin.nav.tokens' },
];

const CONVERSATION_ID_PLACEHOLDER = 'group:grp_... 或 single:hum_...:hum_...';

export function AdminConsole({ adminApi, mediaApi, adminEmail }: AdminConsoleProps) {
  const { t } = useI18n();
  const api = useMemo(() => adminApi ?? createAdminApi(), [adminApi]);
  const media = useMemo(() => mediaApi ?? createMediaApi(), [mediaApi]);
  const [activeView, setActiveView] = useState<AdminView>(() => initialAdminViewFromPath());
  const [dashboard, setDashboard] = useState<AdminDashboard | null>(null);
  const [dashboardLoading, setDashboardLoading] = useState(true);
  const [dashboardError, setDashboardError] = useState('');
  const [conversationID, setConversationID] = useState('');
  const [conversation, setConversation] = useState<AdminConversationMessagesResponse | null>(null);
  const [conversationLoading, setConversationLoading] = useState(false);
  const [conversationError, setConversationError] = useState('');
  const [userQuery, setUserQuery] = useState('');
  const [userResults, setUserResults] = useState<AdminUserSearchResponse | null>(null);
  const [userDetail, setUserDetail] = useState<AdminUserDetailResponse | null>(null);
  const [userFriends, setUserFriends] = useState<AdminUserFriendsResponse | null>(null);
  const [userConversations, setUserConversations] = useState<AdminUserConversationsResponse | null>(null);
  const [userLoading, setUserLoading] = useState(false);
  const [userError, setUserError] = useState('');
  const [testAccountInput, setTestAccountInput] = useState('');
  const [testAccountDisplayName, setTestAccountDisplayName] = useState('');
  const [testAccountPassword, setTestAccountPassword] = useState('');
  const [testAccountResult, setTestAccountResult] = useState<AdminTestAccountCreateResponse | null>(null);
  const [testAccountError, setTestAccountError] = useState('');
  const [testAccountLoading, setTestAccountLoading] = useState(false);
  const [feedbackStatusFilter, setFeedbackStatusFilter] = useState('new');
  const [feedbackList, setFeedbackList] = useState<AdminFeedback[]>([]);
  const [selectedFeedback, setSelectedFeedback] = useState<AdminFeedback | null>(null);
  const [feedbackLoading, setFeedbackLoading] = useState(false);
  const [feedbackError, setFeedbackError] = useState('');
  const [feedbackNotice, setFeedbackNotice] = useState('');
  const [feedbackAdminNote, setFeedbackAdminNote] = useState('');
  const [feedbackUpdateStatus, setFeedbackUpdateStatus] = useState('');
  const [feedbackAttachmentURLs, setFeedbackAttachmentURLs] = useState<Record<string, string>>({});
  const [feedbackAttachmentError, setFeedbackAttachmentError] = useState('');
  const [feedbackLoaded, setFeedbackLoaded] = useState(false);
  const [configTab, setConfigTab] = useState<'configmaps' | 'secrets'>('configmaps');
  const [configMaps, setConfigMaps] = useState<AdminConfigMapSummary[]>([]);
  const [configMapDetail, setConfigMapDetail] = useState<AdminConfigMapDetail | null>(null);
  const [secrets, setSecrets] = useState<AdminSecretSummary[]>([]);
  const [secretDetail, setSecretDetail] = useState<AdminSecretDetail | null>(null);
  const [configLoading, setConfigLoading] = useState(false);
  const [configDetailLoading, setConfigDetailLoading] = useState(false);
  const [configError, setConfigError] = useState('');
  const [configDetailError, setConfigDetailError] = useState('');
  const [configLoaded, setConfigLoaded] = useState(false);
  const [configNotice, setConfigNotice] = useState('');
  const configDetailRef = useRef<HTMLElement | null>(null);
  const [llmProviders, setLLMProviders] = useState<AdminLLMProvider[]>([]);
  const [llmActiveId, setLLMActiveId] = useState('');
  const [llmRuntimeDeployment, setLLMRuntimeDeployment] = useState('');
  const [llmLoading, setLLMLoading] = useState(false);
  const [llmLoaded, setLLMLoaded] = useState(false);
  const [llmError, setLLMError] = useState('');
  const [llmNotice, setLLMNotice] = useState('');
  const [llmEditingId, setLLMEditingId] = useState('');
  const [llmSaving, setLLMSaving] = useState(false);
  const [llmForm, setLLMForm] = useState<AdminLLMForm>(emptyLLMForm());
  const [llmModels, setLLMModels] = useState<string[]>([]);
  const [llmModelsLoading, setLLMModelsLoading] = useState(false);
  const [llmModelsError, setLLMModelsError] = useState('');
  const [tokenStats, setTokenStats] = useState<AdminTokenStatsResponse | null>(null);
  const [tokenStatsLoading, setTokenStatsLoading] = useState(false);
  const [tokenStatsLoaded, setTokenStatsLoaded] = useState(false);
  const [tokenStatsError, setTokenStatsError] = useState('');
  const [tokenStatsFrom, setTokenStatsFrom] = useState(() => dayString(new Date()));
  const [tokenStatsTo, setTokenStatsTo] = useState(() => dayString(new Date()));
  const [tokenStatsGroupBy, setTokenStatsGroupBy] = useState<AdminTokenStatsGroupBy>('provider');
  const [paymentRouter, setPaymentRouter] = useState<AdminPaymentRouterState | null>(null);
  const [paymentRouterSelection, setPaymentRouterSelection] = useState<AdminPaymentProvider | ''>('');
  const [paymentRouterLoading, setPaymentRouterLoading] = useState(false);
  const [paymentRouterLoaded, setPaymentRouterLoaded] = useState(false);
  const [paymentRouterSaving, setPaymentRouterSaving] = useState(false);
  const [paymentRouterError, setPaymentRouterError] = useState('');
  const [paymentRouterNotice, setPaymentRouterNotice] = useState('');

  // 页面标题跟随当前管理页，便于浏览器多标签与自动化区分。
  useEffect(() => {
    const labelKey = navItems.find((item) => item.key === activeView)?.labelKey ?? 'admin.page.dashboard';
    document.title = `${t(labelKey)} · ${t('admin.brand.title')}`;
  }, [activeView, t]);

  // Secret / ConfigMap 详情位于列表下方（首屏外）：数据到达后滚动到详情，
  // 让点击行有可见反馈；jsdom 没有 scrollIntoView，测试环境做能力判断。
  useEffect(() => {
    if (!configMapDetail && !secretDetail) {
      return;
    }
    const node = configDetailRef.current;
    node?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' });
  }, [configMapDetail, secretDetail]);

  useEffect(() => {
    let active = true;
    const attachments = feedbackAttachmentsFromMeta(selectedFeedback?.clientMeta);
    setFeedbackAttachmentURLs({});
    setFeedbackAttachmentError('');
    if (attachments.length === 0) {
      return () => {
        active = false;
      };
    }
    Promise.all(
      attachments.map(async (attachment) => {
        const result = await media.getDownloadURL(attachment.mediaId);
        return [attachment.mediaId, result.downloadUrl] as const;
      }),
    )
      .then((entries) => {
        if (active) {
          setFeedbackAttachmentURLs(Object.fromEntries(entries));
        }
      })
      .catch((error) => {
        if (active) {
          setFeedbackAttachmentError(errorMessage(error, 'Could not load feedback images'));
        }
      });
    return () => {
      active = false;
    };
  }, [media, selectedFeedback]);

  useEffect(() => {
    let active = true;
    setDashboardLoading(true);
    setDashboardError('');
    api
      .getDashboard()
      .then((data) => {
        if (!active) {
          return;
        }
        setDashboard(data);
      })
      .catch((error) => {
        if (active) {
          setDashboardError(errorMessage(error, 'Could not load admin dashboard'));
        }
      })
      .finally(() => {
        if (active) {
          setDashboardLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [api]);

  useEffect(() => {
    if (activeView === 'feedback') {
      void loadFeedback('new');
    }
    // 只在首屏按 URL 直达时触发；后续切 tab 由 switchView 懒加载。
  }, []);

  useEffect(() => {
    if (activeView === 'config' && !configLoaded && !configLoading) {
      void loadConfig();
    }
    if (activeView === 'llm' && !llmLoaded && !llmLoading) {
      void loadLLMProviders();
    }
    if (activeView === 'payment' && !paymentRouterLoaded && !paymentRouterLoading) {
      void loadPaymentRouter();
    }
    if (activeView === 'tokens' && !tokenStatsLoaded && !tokenStatsLoading) {
      void loadTokenStats();
    }
    // 只在首屏按 URL 直达时触发；后续切 tab 由 switchView 懒加载。
  }, []);

  async function loadConversation(nextConversationID = conversationID) {
    const trimmed = nextConversationID.trim();
    if (!trimmed) {
      setConversationError('Conversation ID is required');
      return;
    }
    setConversationID(trimmed);
    setConversationLoading(true);
    setConversationError('');
    setConversation(null);
    setActiveView('conversation');
    try {
      const data = await api.getConversationMessages(trimmed);
      setConversation(data);
    } catch (error) {
      setConversationError(errorMessage(error, 'Could not load conversation'));
    } finally {
      setConversationLoading(false);
    }
  }

  async function searchUsers(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    await loadUsers(userQuery);
  }

  async function loadUsers(query: string) {
    setUserLoading(true);
    setUserError('');
    setUserDetail(null);
    setUserFriends(null);
    setUserConversations(null);
    try {
      const data = await api.searchUsers(query.trim());
      setUserResults(data);
    } catch (error) {
      setUserResults(null);
      setUserError(errorMessage(error, 'Could not search users'));
    } finally {
      setUserLoading(false);
    }
  }

  async function openUser(user: AdminUser) {
    setUserLoading(true);
    setUserError('');
    setUserDetail(null);
    setUserFriends(null);
    setUserConversations(null);
    try {
      const [detail, friends, conversations] = await Promise.all([
        api.getUserDetail(user.userId),
        api.getUserFriends(user.userId),
        api.getUserConversations(user.userId),
      ]);
      setUserDetail(detail);
      setUserFriends(friends);
      setUserConversations(conversations);
    } catch (error) {
      setUserError(errorMessage(error, 'Could not load user detail'));
    } finally {
      setUserLoading(false);
    }
  }

  async function createTestAccount(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const email = normalizeTestAccountEmail(testAccountInput);
    if (!email) {
      setTestAccountError('Email or name is required');
      return;
    }
    setTestAccountLoading(true);
    setTestAccountError('');
    setTestAccountResult(null);
    try {
      const data = await api.createTestAccount({
        email,
        displayName: testAccountDisplayName.trim() || undefined,
        password: testAccountPassword || undefined,
      });
      setTestAccountResult(data);
      setTestAccountInput('');
      setTestAccountDisplayName('');
      setTestAccountPassword('');
      await loadUsers(userQuery);
    } catch (error) {
      setTestAccountError(errorMessage(error, 'Could not create test account'));
    } finally {
      setTestAccountLoading(false);
    }
  }

  async function loadFeedback(status = feedbackStatusFilter) {
    setFeedbackLoading(true);
    setFeedbackError('');
    setFeedbackNotice('');
    try {
      const data = await api.listFeedback({ status });
      setFeedbackList(data.items);
      setFeedbackLoaded(true);
    } catch (error) {
      setFeedbackList([]);
      setFeedbackError(errorMessage(error, 'Could not load feedback'));
    } finally {
      setFeedbackLoading(false);
    }
  }

  async function openFeedback(item: AdminFeedback) {
    setFeedbackLoading(true);
    setFeedbackError('');
    setFeedbackNotice('');
    try {
      const data = await api.getFeedback(item.feedbackId);
      setSelectedFeedback(data.feedback);
      setFeedbackUpdateStatus(data.feedback.status);
      setFeedbackAdminNote(data.feedback.adminNote ?? '');
    } catch (error) {
      setFeedbackError(errorMessage(error, 'Could not load feedback detail'));
    } finally {
      setFeedbackLoading(false);
    }
  }

  async function saveFeedback(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selectedFeedback) {
      return;
    }
    setFeedbackLoading(true);
    setFeedbackError('');
    setFeedbackNotice('');
    try {
      const data = await api.updateFeedback(selectedFeedback.feedbackId, {
        status: feedbackUpdateStatus,
        adminNote: feedbackAdminNote,
      });
      setSelectedFeedback(data.feedback);
      setFeedbackUpdateStatus(data.feedback.status);
      setFeedbackAdminNote(data.feedback.adminNote ?? '');
      setFeedbackList((items) => items.map((item) => (item.feedbackId === data.feedback.feedbackId ? data.feedback : item)));
      setFeedbackNotice('反馈已更新');
    } catch (error) {
      setFeedbackError(errorMessage(error, 'Could not update feedback'));
    } finally {
      setFeedbackLoading(false);
    }
  }

  function switchView(view: AdminView) {
    setActiveView(view);
    if (view === 'users' && userResults === null && !userLoading) {
      void loadUsers('');
    }
    if (view === 'feedback' && !feedbackLoaded && !feedbackLoading) {
      void loadFeedback(feedbackStatusFilter);
    }
    if (view === 'config' && !configLoaded && !configLoading) {
      void loadConfig();
    }
    if (view === 'llm' && !llmLoaded && !llmLoading) {
      void loadLLMProviders();
    }
    if (view === 'payment' && !paymentRouterLoaded && !paymentRouterLoading) {
      void loadPaymentRouter();
    }
    if (view === 'tokens' && !tokenStatsLoaded && !tokenStatsLoading) {
      void loadTokenStats();
    }
  }

  async function loadConfig() {
    setConfigLoading(true);
    setConfigError('');
    setConfigNotice('');
    try {
      const [configMapList, secretList] = await Promise.all([api.listConfigMaps(), api.listSecrets()]);
      setConfigMaps(configMapList.items);
      setSecrets(secretList.items);
      setConfigLoaded(true);
    } catch (error) {
      setConfigError(errorMessage(error, 'Could not load configuration'));
    } finally {
      setConfigLoading(false);
    }
  }

  async function openConfigMap(name: string) {
    setConfigDetailLoading(true);
    setConfigDetailError('');
    setConfigNotice('');
    setSecretDetail(null);
    try {
      setConfigMapDetail(await api.getConfigMap(name));
    } catch (error) {
      setConfigMapDetail(null);
      setConfigDetailError(errorMessage(error, 'Could not load ConfigMap'));
    } finally {
      setConfigDetailLoading(false);
    }
  }

  async function openSecret(name: string) {
    setConfigDetailLoading(true);
    setConfigDetailError('');
    setConfigNotice('');
    setConfigMapDetail(null);
    try {
      setSecretDetail(await api.getSecret(name));
    } catch (error) {
      setSecretDetail(null);
      setConfigDetailError(errorMessage(error, 'Could not load Secret'));
    } finally {
      setConfigDetailLoading(false);
    }
  }

  async function copyConfigValue(value: string, label: string) {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(value);
      } else {
        fallbackCopy(value);
      }
      setConfigNotice(`${label} 已复制`);
    } catch {
      setConfigNotice('复制失败，请手动选择文本');
    }
  }

  async function loadLLMProviders() {
    setLLMLoading(true);
    setLLMError('');
    setLLMNotice('');
    try {
      const data = await api.listLLMProviders();
      setLLMProviders(data.items);
      setLLMActiveId(data.activeId);
      setLLMRuntimeDeployment(data.runtimeDeployment);
      setLLMLoaded(true);
    } catch (error) {
      setLLMProviders([]);
      setLLMError(errorMessage(error, 'Could not load LLM providers'));
    } finally {
      setLLMLoading(false);
    }
  }

  function editLLMProvider(provider: AdminLLMProvider) {
    setLLMEditingId(provider.id);
    setLLMModels(provider.model ? [provider.model] : []);
    setLLMModelsError('');
    setLLMForm({
      id: provider.id,
      displayName: provider.displayName,
      baseUrl: provider.baseUrl,
      model: provider.model,
      enabled: provider.enabled,
      isDefault: provider.isDefault,
      apiKey: '',
    });
    setLLMNotice('');
    setLLMError('');
  }

  function resetLLMForm() {
    setLLMEditingId('');
    setLLMForm(emptyLLMForm());
    setLLMModels([]);
    setLLMModelsError('');
    setLLMNotice('');
    setLLMError('');
  }

  async function saveLLMProvider(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const request = {
      id: llmForm.id.trim().toLowerCase(),
      displayName: llmForm.displayName.trim(),
      baseUrl: llmForm.baseUrl.trim(),
      model: llmForm.model.trim(),
      enabled: llmForm.enabled,
      isDefault: llmForm.isDefault,
      apiKey: llmForm.apiKey.trim() || undefined,
    };
    if (!request.id || !request.model || !request.baseUrl) {
      setLLMError('Provider id、Base URL 和 model 必填');
      return;
    }
    setLLMSaving(true);
    setLLMError('');
    setLLMNotice('');
    try {
      const data: AdminLLMProviderSaveResponse = llmEditingId
        ? await api.updateLLMProvider(llmEditingId, request)
        : await api.createLLMProvider(request);
      setLLMEditingId(data.provider.id);
      setLLMForm({
        id: data.provider.id,
        displayName: data.provider.displayName,
        baseUrl: data.provider.baseUrl,
        model: data.provider.model,
        enabled: data.provider.enabled,
        isDefault: data.provider.isDefault,
        apiKey: '',
      });
      setLLMModels(data.provider.model ? [data.provider.model] : []);
      await loadLLMProviders();
      setLLMNotice(data.applyMessage || '供应商已保存');
    } catch (error) {
      setLLMError(errorMessage(error, 'Could not save LLM provider'));
    } finally {
      setLLMSaving(false);
    }
  }

  async function fetchLLMModels() {
    const apiKey = llmForm.apiKey.trim();
    if (!apiKey) {
      setLLMModelsError('请先填写 API Key');
      return;
    }
    setLLMModelsLoading(true);
    setLLMModelsError('');
    setLLMNotice('');
    try {
      const data = await api.listLLMModels({
        apiKey,
        baseUrl: llmForm.baseUrl.trim() || undefined,
      });
      setLLMModels(data.models);
      setLLMForm((current) => ({
        ...current,
        model: data.models.includes(current.model) ? current.model : data.defaultModel || current.model,
      }));
      setLLMNotice(`已拉取 ${data.models.length} 个模型，默认 ${data.defaultModel}`);
    } catch (error) {
      setLLMModels([]);
      setLLMModelsError(errorMessage(error, 'Could not fetch models'));
    } finally {
      setLLMModelsLoading(false);
    }
  }

  async function toggleLLMProvider(provider: AdminLLMProvider) {
    setLLMSaving(true);
    setLLMError('');
    setLLMNotice('');
    try {
      const data = await api.updateLLMProvider(provider.id, {
        id: provider.id,
        displayName: provider.displayName,
        baseUrl: provider.baseUrl,
        model: provider.model,
        enabled: !provider.enabled,
        isDefault: provider.isDefault,
        apiKey: undefined,
      });
      await loadLLMProviders();
      setLLMNotice(data.applyMessage || (provider.enabled ? '供应商已禁用' : '供应商已启用'));
    } catch (error) {
      setLLMError(errorMessage(error, 'Could not update LLM provider'));
    } finally {
      setLLMSaving(false);
    }
  }

  async function loadTokenStats() {
    setTokenStatsLoading(true);
    setTokenStatsError('');
    try {
      const data = await api.getLLMTokenStats({
        from: tokenStatsFrom,
        to: tokenStatsTo,
        groupBy: tokenStatsGroupBy,
      });
      setTokenStats(data);
      setTokenStatsLoaded(true);
    } catch (error) {
      setTokenStats(null);
      setTokenStatsError(errorMessage(error, 'Could not load token statistics'));
    } finally {
      setTokenStatsLoading(false);
    }
  }

  async function loadPaymentRouter() {
    setPaymentRouterLoading(true);
    setPaymentRouterError('');
    setPaymentRouterNotice('');
    try {
      const data = await api.getPaymentRouter();
      setPaymentRouter(data);
      setPaymentRouterSelection(
        data.provider || data.availableProviders[0] || '',
      );
      setPaymentRouterLoaded(true);
    } catch (error) {
      setPaymentRouterError(errorMessage(error, t('admin.paymentRouter.error.load')));
    } finally {
      setPaymentRouterLoading(false);
    }
  }

  async function savePaymentRouter(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!paymentRouterSelection) {
      setPaymentRouterError(t('admin.paymentRouter.error.select'));
      return;
    }
    setPaymentRouterSaving(true);
    setPaymentRouterError('');
    setPaymentRouterNotice('');
    try {
      const data = await api.updatePaymentRouter({ provider: paymentRouterSelection });
      setPaymentRouter(data);
      setPaymentRouterSelection(data.provider || paymentRouterSelection);
      setPaymentRouterNotice(t('admin.paymentRouter.saved', { provider: data.provider }));
    } catch (error) {
      setPaymentRouterError(errorMessage(error, t('admin.paymentRouter.error.save')));
    } finally {
      setPaymentRouterSaving(false);
    }
  }

  function setTokenPreset(days: number) {
    const today = new Date();
    const from = new Date(today);
    from.setDate(from.getDate() - (days - 1));
    setTokenStatsFrom(dayString(from));
    setTokenStatsTo(dayString(today));
  }

  return (
    <main className="admin-shell">
      <aside className="admin-sidebar" aria-label={t('admin.nav.aria')}>
        <div className="admin-brand">
          <span className="admin-brand-logo" aria-hidden="true">
            <MessageCircle size={20} />
          </span>
          <div>
            <p className="admin-kicker">{t('admin.brand.kicker')}</p>
            <h1>{t('admin.brand.title')}</h1>
            {adminEmail ? <p className="admin-account">{adminEmail}</p> : null}
          </div>
        </div>
        <nav className="admin-nav">
          {navItems.map((item) => (
            <button
              type="button"
              className={item.key === activeView ? 'admin-nav-button active' : 'admin-nav-button'}
              onClick={() => switchView(item.key)}
              key={item.key}
            >
              {t(item.labelKey)}
            </button>
          ))}
        </nav>
      </aside>

      <section className="admin-main">
        {activeView === 'dashboard' && renderDashboard(t, dashboard, dashboardLoading, dashboardError, loadConversation)}
        {activeView === 'conversation' &&
          renderConversation({
            t,
            conversationID,
            setConversationID,
            conversation,
            conversations: dashboard?.recentConversations ?? [],
            loading: conversationLoading,
            error: conversationError,
            listLoading: dashboardLoading,
            listError: dashboardError,
            onSubmit: (event) => {
              event.preventDefault();
              void loadConversation();
            },
            onOpenConversation: loadConversation,
          })}
        {activeView === 'users' &&
          renderUsers({
            t,
            userQuery,
            setUserQuery,
            userResults,
            userDetail,
            userFriends,
            userConversations,
            loading: userLoading,
            error: userError,
            onSearch: searchUsers,
            onOpenUser: openUser,
            onOpenConversation: loadConversation,
            testAccountInput,
            setTestAccountInput,
            testAccountDisplayName,
            setTestAccountDisplayName,
            testAccountPassword,
            setTestAccountPassword,
            testAccountResult,
            testAccountError,
            testAccountLoading,
            onCreateTestAccount: createTestAccount,
          })}
        {activeView === 'config' &&
          renderConfig({
            tab: configTab,
            setTab: (nextTab) => {
              setConfigTab(nextTab);
              setConfigDetailError('');
              setConfigNotice('');
            },
            configMaps,
            configMapDetail,
            secrets,
            secretDetail,
            loading: configLoading,
            detailLoading: configDetailLoading,
            error: configError,
            detailError: configDetailError,
            notice: configNotice,
            onReload: loadConfig,
            onOpenConfigMap: openConfigMap,
            onOpenSecret: openSecret,
            onCopy: copyConfigValue,
            onCloseDetail: () => {
              setConfigMapDetail(null);
              setSecretDetail(null);
              setConfigDetailError('');
            },
            detailRef: configDetailRef,
          })}
        {activeView === 'llm' &&
          renderLLM({
            providers: llmProviders,
            activeId: llmActiveId,
            runtimeDeployment: llmRuntimeDeployment,
            loading: llmLoading,
            saving: llmSaving,
            error: llmError,
            notice: llmNotice,
            editingId: llmEditingId,
            form: llmForm,
            setForm: setLLMForm,
            models: llmModels,
            modelsLoading: llmModelsLoading,
            modelsError: llmModelsError,
            onFetchModels: fetchLLMModels,
            onReload: loadLLMProviders,
            onEdit: editLLMProvider,
            onToggle: toggleLLMProvider,
            onReset: resetLLMForm,
            onSubmit: saveLLMProvider,
          })}
        {activeView === 'tokens' &&
          renderTokenStats({
            stats: tokenStats,
            loading: tokenStatsLoading,
            error: tokenStatsError,
            from: tokenStatsFrom,
            to: tokenStatsTo,
            groupBy: tokenStatsGroupBy,
            setFrom: setTokenStatsFrom,
            setTo: setTokenStatsTo,
            setGroupBy: setTokenStatsGroupBy,
            onPreset: setTokenPreset,
            onSubmit: (event) => {
              event.preventDefault();
              void loadTokenStats();
            },
          })}
        {activeView === 'payment' &&
          renderPaymentRouter({
            t,
            state: paymentRouter,
            selection: paymentRouterSelection,
            setSelection: setPaymentRouterSelection,
            loading: paymentRouterLoading,
            saving: paymentRouterSaving,
            error: paymentRouterError,
            notice: paymentRouterNotice,
            onReload: loadPaymentRouter,
            onSubmit: savePaymentRouter,
          })}
        {activeView === 'feedback' &&
          renderFeedback({
            t,
            statusFilter: feedbackStatusFilter,
            setStatusFilter: setFeedbackStatusFilter,
            items: feedbackList,
            loaded: feedbackLoaded,
            selectedFeedback,
            updateStatus: feedbackUpdateStatus,
            setUpdateStatus: setFeedbackUpdateStatus,
            adminNote: feedbackAdminNote,
            setAdminNote: setFeedbackAdminNote,
            loading: feedbackLoading,
            error: feedbackError,
            notice: feedbackNotice,
            attachmentURLs: feedbackAttachmentURLs,
            attachmentError: feedbackAttachmentError,
            onReload: loadFeedback,
            onOpen: openFeedback,
            onSave: saveFeedback,
          })}
      </section>
    </main>
  );
}

function initialAdminViewFromPath(): AdminView {
  const { pathname } = window.location;
  if (pathname === '/admin/feedback' || pathname.startsWith('/admin/feedback/')) {
    return 'feedback';
  }
  if (pathname === '/admin/config' || pathname.startsWith('/admin/config/')) {
    return 'config';
  }
  if (pathname === '/admin/llm' || pathname.startsWith('/admin/llm/')) {
    return 'llm';
  }
  if (pathname === '/admin/payment' || pathname.startsWith('/admin/payment/')) {
    return 'payment';
  }
  if (pathname === '/admin/tokens' || pathname.startsWith('/admin/tokens/')) {
    return 'tokens';
  }
  return 'dashboard';
}

// errorMessage 把后端的 {code,message} 错误带进管理台，避免只显示笼统的失败文案。
function errorMessage(error: unknown, fallback: string) {
  const message = error instanceof Error ? error.message.trim() : '';
  return message ? `${fallback}: ${message}` : fallback;
}

// normalizeTestAccountEmail 与 BFF 保持一致：裸名称补 <name>@test.local。
function normalizeTestAccountEmail(raw: string) {
  const value = raw.trim().toLowerCase();
  if (!value) {
    return '';
  }
  return value.includes('@') ? value : `${value}@test.local`;
}

function TableHeader({ labels, className = '' }: { labels: string[]; className?: string }) {
  return (
    <div className={`admin-table-header ${className}`.trim()} role="row">
      {labels.map((label) => (
        <span role="columnheader" key={label}>
          {label}
        </span>
      ))}
    </div>
  );
}

function renderDashboard(
  t: TFunction,
  dashboard: AdminDashboard | null,
  loading: boolean,
  error: string,
  onOpenConversation: (conversationID: string) => void,
) {
  if (loading) {
    return <p className="admin-status">{t('admin.status.loadingDashboard')}</p>;
  }
  if (error) {
    return <p className="admin-error">{error}</p>;
  }
  if (!dashboard) {
    return <p className="admin-empty">No dashboard data</p>;
  }

  const cards = [
    { label: t('admin.metrics.totalUsers'), value: formatCount(dashboard.totals.users), icon: Users },
    { label: t('admin.metrics.conversations'), value: formatCount(dashboard.totals.conversations), icon: MessageSquareText },
    { label: t('admin.metrics.messages'), value: formatCount(dashboard.totals.messages), icon: Database },
  ];

  return (
    <div className="admin-page">
      <header className="admin-page-header">
        <h2>{t('admin.page.dashboard')}</h2>
      </header>
      <section className="admin-stat-grid" aria-label="Overview cards">
        {cards.map((card) => {
          const Icon = card.icon;
          return (
            <article className="admin-stat-card" key={card.label}>
              <Icon aria-hidden="true" size={18} />
              <span>{card.label}</span>
              <strong>{card.value}</strong>
            </article>
          );
        })}
      </section>
      <section className="admin-dashboard-recent">
        <h3>{t('admin.recent.title')}</h3>
        {dashboard.recentConversations.length === 0 ? (
          <p className="admin-empty">{t('admin.recent.empty')}</p>
        ) : (
          <div className="admin-table" role="table" aria-label="Recent conversations">
            <TableHeader labels={[t('admin.table.conversationId'), t('admin.table.maxSeq')]} />
            {dashboard.recentConversations.map((conversation) => (
              <button
                type="button"
                className="admin-row"
                key={conversation.conversationId}
                onClick={() => onOpenConversation(conversation.conversationId)}
              >
                <span>{conversation.conversationId}</span>
                <span>{t('admin.table.maxSeq')} {formatCount(conversation.maxSeq)}</span>
              </button>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}

function renderConversation({
  t,
  conversationID,
  setConversationID,
  conversation,
  conversations,
  loading,
  error,
  listLoading,
  listError,
  onSubmit,
  onOpenConversation,
}: {
  t: TFunction;
  conversationID: string;
  setConversationID: (value: string) => void;
  conversation: AdminConversationMessagesResponse | null;
  conversations: AdminConversation[];
  loading: boolean;
  error: string;
  listLoading: boolean;
  listError: string;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  onOpenConversation: (conversationID: string) => void;
}) {
  return (
    <div className="admin-page">
      <header className="admin-page-header">
        <div>
          <h2>{t('admin.page.conversation')}</h2>
          <p className="admin-page-copy">
            会话 id 使用 <code>group:grp_...</code> / <code>single:hum_...:hum_...</code>；旧内部 id 仍可入站（后端兼容）。
          </p>
        </div>
      </header>
      <form className="admin-inline-form" onSubmit={onSubmit}>
        <label>
          <span>Conversation ID</span>
          <input
            value={conversationID}
            onChange={(event) => setConversationID(event.target.value)}
            placeholder={CONVERSATION_ID_PLACEHOLDER}
          />
        </label>
        <button type="submit" className="admin-primary-button">
          <Search aria-hidden="true" size={16} />
          Load conversation
        </button>
      </form>
      {loading && <p className="admin-status">Loading conversation</p>}
      {error && <p className="admin-error">{error}</p>}
      <section className="admin-detail-panel">
        <h3>{t('admin.recent.title')}</h3>
        {listLoading && <p className="admin-status">Loading conversation list</p>}
        {listError && <p className="admin-error">{listError}</p>}
        {!listLoading && !listError && conversations.length === 0 && (
          <p className="admin-empty">{t('admin.recent.empty')}</p>
        )}
        {!listLoading && !listError && conversations.length > 0 && (
          <div className="admin-table" role="table" aria-label="Conversation browse list">
            <TableHeader className="admin-row-conversation" labels={['Conversation ID', 'Max seq', 'Summary', 'Last activity']} />
            {conversations.map((item) => (
              <button
                type="button"
                className="admin-row admin-row-conversation"
                key={item.conversationId}
                onClick={() => onOpenConversation(item.conversationId)}
                aria-label={`Open conversation ${item.conversationId}`}
              >
                <span>{item.conversationId}</span>
                <span>{t('admin.table.maxSeq')} {formatCount(item.maxSeq)}</span>
                <span>{conversationSummary(item)}</span>
                <span>{formatAdminTimestamp(item.maxSeqTime || item.lastMessage?.createdAt || item.lastMessage?.sendTime)}</span>
              </button>
            ))}
          </div>
        )}
      </section>
      {conversation && (
        <section className="admin-detail-panel" aria-label="Loaded conversation">
          <h3>{conversation.conversationId}</h3>
          {conversation.messages.length === 0 ? (
            <p className="admin-empty">No messages found</p>
          ) : (
            <div className="admin-message-list" aria-label="Conversation messages">
              {conversation.messages.map((message) => (
                <article className="admin-message-row" key={message.serverMsgId}>
                  <div className="admin-message-meta">
                    <strong>seq {message.seq}</strong>
                    <span>{message.messageOrigin}</span>
                    <code>{message.serverMsgId}</code>
                  </div>
                  <p>{message.content}</p>
                  <small>
                    from {message.senderId}
                    {message.receiverId ? ` to ${message.receiverId}` : ''}
                    {message.groupId ? ` in ${message.groupId}` : ''}
                  </small>
                  <small>{formatAdminTimestamp(message.createdAt || message.sendTime)}</small>
                </article>
              ))}
            </div>
          )}
        </section>
      )}
      {!conversation && !loading && !error && (
        <p className="admin-empty">Enter a conversation id or pick one from the list above.</p>
      )}
    </div>
  );
}

function renderUsers({
  t,
  userQuery,
  setUserQuery,
  userResults,
  userDetail,
  userFriends,
  userConversations,
  loading,
  error,
  onSearch,
  onOpenUser,
  onOpenConversation,
  testAccountInput,
  setTestAccountInput,
  testAccountDisplayName,
  setTestAccountDisplayName,
  testAccountPassword,
  setTestAccountPassword,
  testAccountResult,
  testAccountError,
  testAccountLoading,
  onCreateTestAccount,
}: {
  t: TFunction;
  userQuery: string;
  setUserQuery: (value: string) => void;
  userResults: AdminUserSearchResponse | null;
  userDetail: AdminUserDetailResponse | null;
  userFriends: AdminUserFriendsResponse | null;
  userConversations: AdminUserConversationsResponse | null;
  loading: boolean;
  error: string;
  onSearch: (event: FormEvent<HTMLFormElement>) => void;
  onOpenUser: (user: AdminUser) => void;
  onOpenConversation: (conversationID: string) => void;
  testAccountInput: string;
  setTestAccountInput: (value: string) => void;
  testAccountDisplayName: string;
  setTestAccountDisplayName: (value: string) => void;
  testAccountPassword: string;
  setTestAccountPassword: (value: string) => void;
  testAccountResult: AdminTestAccountCreateResponse | null;
  testAccountError: string;
  testAccountLoading: boolean;
  onCreateTestAccount: (event: FormEvent<HTMLFormElement>) => void;
}) {
  return (
    <div className="admin-page">
      <header className="admin-page-header">
        <div>
          <h2>{t('admin.page.users')}</h2>
          <p className="admin-page-copy">按 email 或 public user id（hum_...）查询；展示的 user id 一律是 public id。</p>
        </div>
      </header>
      <form className="admin-inline-form" onSubmit={onSearch}>
        <label>
          <span>Email or user ID</span>
          <input
            value={userQuery}
            onChange={(event) => setUserQuery(event.target.value)}
            placeholder="alice@test.local 或 hum_..."
          />
        </label>
        <button type="submit" className="admin-primary-button">
          <Search aria-hidden="true" size={16} />
          Search users
        </button>
      </form>
      <section className="admin-detail-panel" role="region" aria-label="Create test account">
        <h3>Create test account</h3>
        <p className="admin-hint">
          按 email 创建测试账户：可填完整邮箱，或只填名称（服务端补成 &lt;name&gt;@test.local）。同邮箱重复创建会重置该测试账户的密码。
        </p>
        <form className="admin-inline-form" onSubmit={onCreateTestAccount}>
          <label>
            <span>Email or name</span>
            <input
              value={testAccountInput}
              onChange={(event) => setTestAccountInput(event.target.value)}
              placeholder="test_user1"
            />
          </label>
          <label>
            <span>Display name (optional)</span>
            <input
              value={testAccountDisplayName}
              onChange={(event) => setTestAccountDisplayName(event.target.value)}
            />
          </label>
          <label>
            <span>Password (optional, auto-generated)</span>
            <input
              value={testAccountPassword}
              onChange={(event) => setTestAccountPassword(event.target.value)}
              autoComplete="new-password"
            />
          </label>
          <button type="submit" className="admin-primary-button" disabled={testAccountLoading}>
            <Users aria-hidden="true" size={16} />
            {testAccountLoading ? 'Creating…' : 'Create test account'}
          </button>
        </form>
        {testAccountError && <p className="admin-error">{testAccountError}</p>}
        {testAccountResult && (
          <dl className="admin-definition-grid" aria-label="Test account credentials">
            <dt>Email</dt>
            <dd>{testAccountResult.user.email}</dd>
            <dt>User ID</dt>
            <dd><code>{testAccountResult.user.userId}</code></dd>
            <dt>Password</dt>
            <dd>
              <code>{testAccountResult.password}</code>（仅本次显示，请立即保存）
            </dd>
            <dt>Status</dt>
            <dd>{testAccountResult.alreadyExisted ? '已存在的测试账户，密码已重置' : '新建成功'}</dd>
          </dl>
        )}
      </section>
      {loading && <p className="admin-status">Loading user data</p>}
      {error && <p className="admin-error">{error}</p>}
      {!loading && !error && userResults && userResults.users.length === 0 && !userDetail && (
        <p className="admin-empty">No users found</p>
      )}
      {userResults && userResults.users.length > 0 && (
        <div className="admin-table" role="table" aria-label="User browse results">
          <TableHeader
            className="admin-row-user"
            labels={['Display name', 'Email', 'User ID', 'Type', 'Profile', 'Created / Updated']}
          />
          {userResults.users.map((user) => (
            <button
              type="button"
              className="admin-row admin-row-user"
              key={user.userId}
              onClick={() => onOpenUser(user)}
              aria-label={`Open ${user.email}`}
            >
              <span>{displayUserName(user)}</span>
              <span>{user.email}</span>
              <span><code>{user.userId}</code></span>
              <span>{user.accountType}</span>
              <span>{user.region || user.gender || 'No profile metadata'}</span>
              <span>{user.createdAt || user.updatedAt || 'No timestamp'}</span>
            </button>
          ))}
        </div>
      )}
      {userDetail && (
        <section className="admin-detail-panel" aria-label="User detail">
          <h3>{userDetail.user.displayName || userDetail.user.email}</h3>
          <dl className="admin-definition-grid">
            <dt>Email</dt>
            <dd>{userDetail.user.email}</dd>
            <dt>User ID</dt>
            <dd><code>{userDetail.user.userId}</code></dd>
            <dt>Type</dt>
            <dd>{userDetail.user.accountType}</dd>
            <dt>Region</dt>
            <dd>{userDetail.user.region || 'Empty'}</dd>
          </dl>
        </section>
      )}
      {userFriends && (
        <section className="admin-detail-panel" aria-label="Accepted friends">
          <h3>Friends</h3>
          {userFriends.friends.length === 0 ? (
            <p className="admin-empty">No accepted friends</p>
          ) : (
            <div className="admin-table" role="table" aria-label="Accepted friends">
              <TableHeader labels={['Friend', 'User ID', 'Status']} />
              {userFriends.friends.map((friend) => (
                <div className="admin-row-static" key={friend.friendId}>
                  <span>{friend.friend?.email || friend.friendId}</span>
                  <span><code>{friend.friendId}</code></span>
                  <span>{friend.status}</span>
                </div>
              ))}
            </div>
          )}
        </section>
      )}
      {userConversations && (
        <section className="admin-detail-panel" role="region" aria-label="User conversations">
          <h3>Conversations</h3>
          {userConversations.conversations.length === 0 ? (
            <p className="admin-empty">No conversations found</p>
          ) : (
            <div className="admin-table" role="table" aria-label="User conversation list">
              <TableHeader labels={[t('admin.table.conversationId'), t('admin.table.maxSeq')]} />
              {userConversations.conversations.map((conversation) => (
                <button
                  type="button"
                  className="admin-row"
                  key={conversation.conversationId}
                  onClick={() => onOpenConversation(conversation.conversationId)}
                  aria-label={`Open ${conversation.conversationId}`}
                >
                  <span>{conversation.conversationId}</span>
                  <span>{t('admin.table.maxSeq')} {formatCount(conversation.maxSeq)}</span>
                </button>
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  );
}

function renderFeedback({
  t,
  statusFilter,
  setStatusFilter,
  items,
  loaded,
  selectedFeedback,
  updateStatus,
  setUpdateStatus,
  adminNote,
  setAdminNote,
  loading,
  error,
  notice,
  attachmentURLs,
  attachmentError,
  onReload,
  onOpen,
  onSave,
}: {
  t: TFunction;
  statusFilter: string;
  setStatusFilter: (value: string) => void;
  items: AdminFeedback[];
  loaded: boolean;
  selectedFeedback: AdminFeedback | null;
  updateStatus: string;
  setUpdateStatus: (value: string) => void;
  adminNote: string;
  setAdminNote: (value: string) => void;
  loading: boolean;
  error: string;
  notice: string;
  attachmentURLs: Record<string, string>;
  attachmentError: string;
  onReload: (status: string) => void;
  onOpen: (item: AdminFeedback) => void;
  onSave: (event: FormEvent<HTMLFormElement>) => void;
}) {
  return (
    <div className="admin-page admin-feedback-page">
      <header className="admin-page-header">
        <div>
          <h2>{t('admin.page.feedback')}</h2>
          <p className="admin-page-copy">Review user feedback, filter by workflow status, and update triage notes.</p>
        </div>
      </header>
      <form
        className="admin-feedback-toolbar"
        onSubmit={(event) => {
          event.preventDefault();
          onReload(statusFilter);
        }}
      >
        <label className="admin-select-field">
          <span>
            <Filter aria-hidden="true" size={16} />
            Feedback status
          </span>
          <select className="admin-select-control" value={statusFilter} onChange={(event) => setStatusFilter(event.target.value)}>
            {feedbackStatusOptions.map((option) => (
              <option value={option.value} key={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" className="admin-primary-button">
          <RefreshCw aria-hidden="true" size={16} />
          Load feedback
        </button>
      </form>
      {loading && <p className="admin-status">Loading feedback</p>}
      {notice ? <p className="admin-status" role="status">{notice}</p> : null}
      {error ? <p className="admin-error">{error}</p> : null}
      {!loading && !error && loaded && items.length === 0 ? (
        <section className="admin-empty admin-feedback-empty" aria-label="Empty feedback state">
          <Inbox aria-hidden="true" size={24} />
          <div>
            <h3>No feedback yet</h3>
            <p>没有反馈</p>
          </div>
        </section>
      ) : null}
      {items.length > 0 ? (
        <div className="admin-table" role="table" aria-label="Feedback list">
          <TableHeader className="admin-row-feedback" labels={['Title', 'Category', 'Status', 'User', 'Created']} />
          {items.map((item) => (
            <button
              type="button"
              className="admin-row admin-row-feedback"
              key={item.feedbackId}
              onClick={() => onOpen(item)}
              aria-label={`Open feedback ${item.feedbackId}`}
            >
              <span>{item.title}</span>
              <span>{item.category}</span>
              <span className={`admin-status-pill admin-status-${item.status}`}>{statusLabel(item.status)}</span>
              <span><code>{item.userId}</code></span>
              <span>{item.createdAt}</span>
            </button>
          ))}
        </div>
      ) : null}
      {selectedFeedback ? (
        <section className="admin-detail-panel admin-feedback-detail">
          <header className="admin-feedback-detail-header">
            <span className={`admin-status-pill admin-status-${selectedFeedback.status}`}>{statusLabel(selectedFeedback.status)}</span>
            <h3>{selectedFeedback.title}</h3>
          </header>
          <p className="admin-feedback-content">{selectedFeedback.content}</p>
          <dl className="admin-definition-grid">
            <dt>Category</dt>
            <dd>{selectedFeedback.category}</dd>
            <dt>User</dt>
            <dd><code>{selectedFeedback.userId}</code></dd>
            <dt>Created</dt>
            <dd>{selectedFeedback.createdAt}</dd>
            {selectedFeedback.contact ? (
              <>
                <dt>Contact</dt>
                <dd>{selectedFeedback.contact}</dd>
              </>
            ) : null}
          </dl>
          <FeedbackAttachmentsPanel
            attachments={feedbackAttachmentsFromMeta(selectedFeedback.clientMeta)}
            urls={attachmentURLs}
            error={attachmentError}
          />
          <form className="admin-feedback-update-form" onSubmit={onSave}>
            <label className="admin-select-field">
              <span>反馈状态</span>
              <select className="admin-select-control" value={updateStatus} onChange={(event) => setUpdateStatus(event.target.value)}>
                {feedbackStatusOptions.map((option) => (
                  <option value={option.value} key={option.value}>
                    {option.label}
                  </option>
                ))}
              </select>
            </label>
            <label className="admin-textarea-field">
              <span>管理员备注</span>
              <textarea value={adminNote} onChange={(event) => setAdminNote(event.target.value)} />
            </label>
            <button type="submit" className="admin-primary-button">保存反馈处理</button>
          </form>
        </section>
      ) : null}
    </div>
  );
}

function FeedbackAttachmentsPanel({
  attachments,
  urls,
  error,
}: {
  attachments: FeedbackAttachment[];
  urls: Record<string, string>;
  error: string;
}) {
  if (attachments.length === 0) {
    return null;
  }
  return (
    <section className="admin-feedback-attachments" aria-label="反馈图片">
      <h4>反馈图片</h4>
      {error ? <p className="admin-error">{error}</p> : null}
      <div className="admin-feedback-attachment-grid">
        {attachments.map((attachment) => {
          const url = urls[attachment.mediaId];
          return (
            <a
              className="admin-feedback-attachment-card"
              href={url ?? '#'}
              target="_blank"
              rel="noreferrer"
              aria-label={`打开 ${attachment.filename}`}
              key={attachment.mediaId}
            >
              {url ? <img src={url} alt={attachment.filename} /> : <span>图片加载中</span>}
              <small>{attachment.filename}</small>
            </a>
          );
        })}
      </div>
    </section>
  );
}

function feedbackAttachmentsFromMeta(meta: Record<string, unknown> | undefined): FeedbackAttachment[] {
  const raw = meta?.attachments;
  if (!Array.isArray(raw)) {
    return [];
  }
  return raw.flatMap((item) => {
    if (!item || typeof item !== 'object') {
      return [];
    }
    const attachment = item as Record<string, unknown>;
    const mediaId = typeof attachment.mediaId === 'string' ? attachment.mediaId.trim() : '';
    const filename = typeof attachment.filename === 'string' ? attachment.filename.trim() : mediaId;
    if (!mediaId || !filename) {
      return [];
    }
    return [
      {
        mediaId,
        filename,
        sizeBytes: typeof attachment.sizeBytes === 'number' ? attachment.sizeBytes : undefined,
        contentType: typeof attachment.contentType === 'string' ? attachment.contentType : undefined,
      },
    ];
  });
}

const feedbackStatusOptions = [
  { value: 'new', label: 'New' },
  { value: 'triaged', label: 'Triaged' },
  { value: 'planned', label: 'Planned' },
  { value: 'resolved', label: 'Resolved' },
  { value: 'rejected', label: 'Rejected' },
];

function statusLabel(status: string) {
  return feedbackStatusOptions.find((option) => option.value === status)?.label ?? status;
}

function displayUserName(user: AdminUser) {
  return user.displayName || user.name || user.email;
}

function conversationSummary(conversation: AdminConversation) {
  const content = conversation.lastMessage?.content.trim();
  if (content) {
    return content;
  }
  if (conversation.lastMessage?.contentType) {
    return `${conversation.lastMessage.contentType} message`;
  }
  return 'No message summary';
}

// 计数统一走 Intl：335348 → 335,348（中文/英文分组符号一致可读）。
function formatCount(value: number) {
  return new Intl.NumberFormat(getLocale()).format(value);
}

function formatAdminTimestamp(value?: number) {
  if (!value || value <= 0) {
    return 'No timestamp';
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return 'No timestamp';
  }
  return new Intl.DateTimeFormat(getLocale(), {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(date);
}

export default AdminConsole;

function renderConfig({
  tab,
  setTab,
  configMaps,
  configMapDetail,
  secrets,
  secretDetail,
  loading,
  detailLoading,
  error,
  detailError,
  notice,
  onReload,
  onOpenConfigMap,
  onOpenSecret,
  onCopy,
  onCloseDetail,
  detailRef,
}: {
  tab: 'configmaps' | 'secrets';
  setTab: (tab: 'configmaps' | 'secrets') => void;
  configMaps: AdminConfigMapSummary[];
  configMapDetail: AdminConfigMapDetail | null;
  secrets: AdminSecretSummary[];
  secretDetail: AdminSecretDetail | null;
  loading: boolean;
  detailLoading: boolean;
  error: string;
  detailError: string;
  notice: string;
  onReload: () => void;
  onOpenConfigMap: (name: string) => void;
  onOpenSecret: (name: string) => void;
  onCopy: (value: string, label: string) => void;
  onCloseDetail: () => void;
  detailRef: RefObject<HTMLElement | null>;
}) {
  return (
    <div className="admin-page admin-config-page">
      <header className="admin-page-header">
        <div>
          <h2>配置</h2>
          <p className="admin-page-copy">
            只读查看 <code>agents-im</code> 命名空间的 ConfigMap 与 Secret。Secret 只展示 key、长度和掩码，值不可查看。
          </p>
        </div>
        <button type="button" className="admin-secondary-button" onClick={onReload} disabled={loading}>
          <RefreshCw aria-hidden="true" size={16} />
          刷新
        </button>
      </header>

      <div className="admin-config-tabs" role="tablist" aria-label="Configuration resources">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'configmaps'}
          className={tab === 'configmaps' ? 'admin-config-tab active' : 'admin-config-tab'}
          onClick={() => setTab('configmaps')}
        >
          <Settings2 aria-hidden="true" size={16} />
          ConfigMaps
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'secrets'}
          className={tab === 'secrets' ? 'admin-config-tab active' : 'admin-config-tab'}
          onClick={() => setTab('secrets')}
        >
          <KeyRound aria-hidden="true" size={16} />
          Secrets
        </button>
      </div>

      {notice ? <p className="admin-status" role="status">{notice}</p> : null}
      {loading ? <p className="admin-status">Loading configuration</p> : null}
      {error ? <p className="admin-error">{error}</p> : null}
      {detailLoading ? <p className="admin-status">Loading detail</p> : null}
      {detailError ? <p className="admin-error">{detailError}</p> : null}

      {!loading && !error && tab === 'configmaps' && configMaps.length === 0 ? (
        <section className="admin-empty admin-config-empty" aria-label="Empty ConfigMap list">
          <Settings2 aria-hidden="true" size={24} />
          <div>
            <h3>No ConfigMaps found</h3>
            <p>agents-im 命名空间没有 ConfigMap</p>
          </div>
        </section>
      ) : null}

      {!loading && !error && tab === 'configmaps' && configMaps.length > 0 ? (
        <div className="admin-table" role="table" aria-label="ConfigMap list">
          <TableHeader className="admin-row-config" labels={['Name', 'Keys', 'Created']} />
          {configMaps.map((item) => {
            const isSelected = configMapDetail?.name === item.name;
            return (
              <button
                type="button"
                className={`admin-row admin-row-config${isSelected ? ' admin-row-selected' : ''}`}
                key={item.name}
                onClick={() => onOpenConfigMap(item.name)}
                aria-current={isSelected ? 'true' : undefined}
                aria-label={`Open ConfigMap ${item.name}`}
              >
                <span><code>{item.name}</code></span>
                <span>{item.key_count}</span>
                <span>{item.created_at || 'Unknown'}</span>
              </button>
            );
          })}
        </div>
      ) : null}

      {!loading && !error && tab === 'secrets' && secrets.length === 0 ? (
        <section className="admin-empty admin-config-empty" aria-label="Empty Secret list">
          <KeyRound aria-hidden="true" size={24} />
          <div>
            <h3>No Secrets found</h3>
            <p>agents-im 命名空间没有 Secret</p>
          </div>
        </section>
      ) : null}

      {!loading && !error && tab === 'secrets' && secrets.length > 0 ? (
        <div className="admin-table" role="table" aria-label="Secret list">
          <TableHeader className="admin-row-secret" labels={['Name', 'Type', 'Keys', 'Created']} />
          {secrets.map((item) => {
            const isSelected = secretDetail?.name === item.name;
            return (
              <button
                type="button"
                className={`admin-row admin-row-secret${isSelected ? ' admin-row-selected' : ''}`}
                key={item.name}
                onClick={() => onOpenSecret(item.name)}
                aria-current={isSelected ? 'true' : undefined}
                aria-label={`Open Secret ${item.name}`}
              >
                <span><code>{item.name}</code></span>
                <span>{item.type}</span>
                <span>{item.key_count}</span>
                <span>{item.created_at || 'Unknown'}</span>
              </button>
            );
          })}
        </div>
      ) : null}

      {tab === 'configmaps' && configMapDetail ? (
        <section ref={detailRef} tabIndex={-1} className="admin-detail-panel admin-config-detail" aria-label="ConfigMap detail">
          <header className="admin-config-detail-header">
            <div>
              <h3>{configMapDetail.name}</h3>
              <p className="admin-page-copy">
                namespace <code>{configMapDetail.namespace}</code> · created {configMapDetail.created_at || 'unknown'}
              </p>
            </div>
            <button type="button" className="admin-secondary-button" onClick={onCloseDetail}>关闭</button>
          </header>
          {configMapDetail.data.length === 0 ? (
            <p className="admin-empty">ConfigMap 没有数据</p>
          ) : (
            <div className="admin-config-kv-list" role="table" aria-label="ConfigMap data">
              <div className="admin-config-kv-row admin-config-kv-header" role="row">
                <span role="columnheader">Key</span>
                <span role="columnheader">Value</span>
                <span role="columnheader">Length</span>
                <span role="columnheader">Copy</span>
              </div>
              {configMapDetail.data.map((entry) => (
                <div className="admin-config-kv-row" role="row" key={entry.key}>
                  <span role="cell"><code>{entry.key}</code></span>
                  <span role="cell">
                    <pre className={entry.masked ? 'admin-config-value masked' : 'admin-config-value'}>{entry.value}</pre>
                    {entry.masked ? <small className="admin-config-mask-note">敏感 key，已掩码</small> : null}
                  </span>
                  <span role="cell">{entry.length}</span>
                  <span role="cell">
                    {entry.masked ? (
                      <span className="admin-config-mask-note">不可复制</span>
                    ) : (
                      <button
                        type="button"
                        className="admin-secondary-button admin-config-copy"
                        onClick={() => onCopy(entry.value, entry.key)}
                        aria-label={`复制 ${entry.key}`}
                      >
                        <Copy aria-hidden="true" size={14} />
                        复制
                      </button>
                    )}
                  </span>
                </div>
              ))}
            </div>
          )}
        </section>
      ) : null}

      {tab === 'secrets' && secretDetail ? (
        <section ref={detailRef} tabIndex={-1} className="admin-detail-panel admin-config-detail" aria-label="Secret detail">
          <header className="admin-config-detail-header">
            <div>
              <h3>{secretDetail.name}</h3>
              <p className="admin-page-copy">
                type <code>{secretDetail.type || 'Unknown'}</code> · created {secretDetail.created_at || 'unknown'}
              </p>
            </div>
            <button type="button" className="admin-secondary-button" onClick={onCloseDetail}>关闭</button>
          </header>
          <p className="admin-config-warning" role="note">
            <ShieldAlert aria-hidden="true" size={16} />
            Secret 值不可查看。这里只显示 key、字节长度和固定掩码，接口不会返回 Secret 值。
          </p>
          {secretDetail.keys.length === 0 ? (
            <p className="admin-empty">Secret 没有 key</p>
          ) : (
            <div className="admin-table" role="table" aria-label="Secret keys">
              <TableHeader className="admin-row-secret-key" labels={['Key', 'Length', 'Masked']} />
              {secretDetail.keys.map((key) => (
                <div className="admin-row-static admin-row-secret-key" role="row" key={key.key}>
                  <span role="cell"><code>{key.key}</code></span>
                  <span role="cell">{key.length}</span>
                  <span role="cell"><code>{key.masked}</code></span>
                </div>
              ))}
            </div>
          )}
        </section>
      ) : null}
    </div>
  );
}

function emptyLLMForm(): AdminLLMForm {
  return {
    id: 'deepseek',
    displayName: 'DeepSeek',
    baseUrl: 'https://api.deepseek.com',
    model: 'deepseek-chat',
    enabled: true,
    isDefault: true,
    apiKey: '',
  };
}

function dayString(date: Date): string {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  return `${year}-${month}-${day}`;
}

function formatTokens(value: number): string {
  return new Intl.NumberFormat('en-US').format(value);
}

function renderLLM({
  providers,
  activeId,
  runtimeDeployment,
  loading,
  saving,
  error,
  notice,
  editingId,
  form,
  setForm,
  models,
  modelsLoading,
  modelsError,
  onFetchModels,
  onReload,
  onEdit,
  onToggle,
  onReset,
  onSubmit,
}: {
  providers: AdminLLMProvider[];
  activeId: string;
  runtimeDeployment: string;
  loading: boolean;
  saving: boolean;
  error: string;
  notice: string;
  editingId: string;
  form: AdminLLMForm;
  setForm: (form: AdminLLMForm) => void;
  models: string[];
  modelsLoading: boolean;
  modelsError: string;
  onFetchModels: () => void;
  onReload: () => void;
  onEdit: (provider: AdminLLMProvider) => void;
  onToggle: (provider: AdminLLMProvider) => void;
  onReset: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}) {
  const modelOptions = Array.from(
    new Set([...(models.length > 0 ? models : []), form.model || 'deepseek-chat'].filter(Boolean)),
  );
  return (
    <div className="admin-page admin-llm-page">
      <header className="admin-page-header">
        <div>
          <h2>LLM 管理</h2>
          <p className="admin-page-copy">
            API Key 只写不读：保存到 <code>llm-&lt;provider-id&gt;-api-key</code> Secret，页面只显示
            masked（last4）。保存后自动更新 <code>{runtimeDeployment || 'agent-runtime-uat'}</code> 并滚动重启。
          </p>
        </div>
        <button type="button" className="admin-secondary-button" onClick={onReload} disabled={loading}>
          <RefreshCw aria-hidden="true" size={16} />
          刷新
        </button>
      </header>

      {notice ? <p className="admin-status" role="status">{notice}</p> : null}
      {error ? <p className="admin-error">{error}</p> : null}

      <form className="admin-llm-form" onSubmit={onSubmit}>
        <div className="admin-form-grid">
          <label className="admin-form-wide">
            <span>DeepSeek API Key {editingId ? '（留空表示保持不变）' : ''}</span>
            <div className="admin-key-row">
              <input
                type="password"
                value={form.apiKey}
                onChange={(event) => setForm({ ...form, apiKey: event.target.value })}
                placeholder={editingId ? '留空表示保持现有 key' : 'sk-...（只写不读）'}
                autoComplete="new-password"
                spellCheck={false}
              />
              <button
                type="button"
                className="admin-secondary-button"
                onClick={onFetchModels}
                disabled={modelsLoading || saving}
              >
                {modelsLoading ? '拉取中…' : '拉取模型'}
              </button>
            </div>
            <small className="admin-field-hint">
              Key 只在内存中用于请求 <code>GET /models</code>，不落库、不写日志、不在响应中回显。
            </small>
          </label>
          <label>
            <span>Model（来自 DeepSeek /models）</span>
            <select
              value={form.model}
              onChange={(event) => setForm({ ...form, model: event.target.value })}
            >
              {modelOptions.map((model) => (
                <option value={model} key={model}>{model}</option>
              ))}
            </select>
          </label>
        </div>
        {modelsError ? <p className="admin-error">{modelsError}</p> : null}
        <details className="admin-llm-advanced">
          <summary>高级选项（Provider ID / 显示名 / Base URL）</summary>
          <div className="admin-form-grid">
            <label>
              <span>Provider ID</span>
              <input
                value={form.id}
                onChange={(event) => setForm({ ...form, id: event.target.value })}
                placeholder="deepseek"
                disabled={Boolean(editingId)}
              />
            </label>
            <label>
              <span>显示名称</span>
              <input
                value={form.displayName}
                onChange={(event) => setForm({ ...form, displayName: event.target.value })}
                placeholder="DeepSeek"
              />
            </label>
            <label className="admin-form-wide">
              <span>Base URL</span>
              <input
                value={form.baseUrl}
                onChange={(event) => setForm({ ...form, baseUrl: event.target.value })}
                placeholder="https://api.deepseek.com"
              />
            </label>
          </div>
        </details>
        <div className="admin-form-actions">
          <label className="admin-checkbox">
            <input
              type="checkbox"
              checked={form.enabled}
              onChange={(event) => setForm({ ...form, enabled: event.target.checked })}
            />
            启用
          </label>
          <label className="admin-checkbox">
            <input
              type="checkbox"
              checked={form.isDefault}
              onChange={(event) => setForm({ ...form, isDefault: event.target.checked })}
            />
            默认
          </label>
          <button type="submit" className="admin-primary-button" disabled={saving}>
            {saving ? '保存中…' : editingId ? '保存修改' : '新增供应商'}
          </button>
          {editingId ? (
            <button type="button" className="admin-secondary-button" onClick={onReset} disabled={saving}>
              取消编辑
            </button>
          ) : null}
          <span className="admin-field-hint">保存后自动写入 Secret 并滚动重启 {runtimeDeployment || 'agent-runtime-uat'}</span>
        </div>
      </form>

      {loading ? <p className="admin-status">Loading LLM providers</p> : null}
      {!loading && !error && providers.length === 0 ? (
        <section className="admin-empty admin-config-empty" aria-label="Empty LLM provider list">
          <Settings2 aria-hidden="true" size={24} />
          <div>
            <h3>暂无 LLM 供应商</h3>
            <p>填写 DeepSeek key 后保存；没有 key 时 runtime 继续使用 mock。</p>
          </div>
        </section>
      ) : null}
      {!loading && providers.length > 0 ? (
        <div className="admin-table" role="table" aria-label="LLM provider list">
          <TableHeader
            className="admin-row-llm"
            labels={['Provider', 'Model / Base URL', '默认', '状态', 'API Key', '操作']}
          />
          {providers.map((provider) => (
            <div className="admin-row admin-row-static admin-row-llm" role="row" key={provider.id}>
              <span role="cell">
                <code>{provider.id}</code>
                <small>{provider.displayName}</small>
                {provider.id === activeId ? <small>runtime active</small> : null}
              </span>
              <span role="cell">
                <code>{provider.model}</code>
                <small>{provider.baseUrl || '—'}</small>
              </span>
              <span role="cell">{provider.isDefault ? '默认' : '—'}</span>
              <span role="cell">{provider.enabled ? '已启用' : '已禁用'}</span>
              <span role="cell"><code>{provider.keyMasked || '未配置'}</code></span>
              <span role="cell" className="admin-row-actions">
                <button type="button" className="admin-secondary-button" onClick={() => onEdit(provider)}>
                  编辑
                </button>
                <button
                  type="button"
                  className="admin-secondary-button"
                  onClick={() => onToggle(provider)}
                  disabled={saving}
                >
                  {provider.enabled ? '禁用' : '启用'}
                </button>
              </span>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function renderPaymentRouter({
  t,
  state,
  selection,
  setSelection,
  loading,
  saving,
  error,
  notice,
  onReload,
  onSubmit,
}: {
  t: TFunction;
  state: AdminPaymentRouterState | null;
  selection: AdminPaymentProvider | '';
  setSelection: (provider: AdminPaymentProvider) => void;
  loading: boolean;
  saving: boolean;
  error: string;
  notice: string;
  onReload: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}) {
  const providers: AdminPaymentProvider[] =
    state?.availableProviders?.length ? state.availableProviders : ['creem', 'waffo', 'alipay'];
  return (
    <div className="admin-page admin-payment-router-page">
      <header className="admin-page-header">
        <div>
          <h2>{t('admin.paymentRouter.title')}</h2>
          <p className="admin-page-copy">{t('admin.paymentRouter.description')}</p>
        </div>
        <button type="button" className="admin-secondary-button" onClick={onReload} disabled={loading || saving}>
          <RefreshCw aria-hidden="true" size={16} />
          {t('admin.paymentRouter.reload')}
        </button>
      </header>

      {notice ? <p className="admin-status" role="status">{notice}</p> : null}
      {error ? <p className="admin-error" role="alert">{error}</p> : null}
      {loading ? <p className="admin-status">{t('admin.paymentRouter.loading')}</p> : null}

      {state ? (
        <>
          <section className="admin-detail-panel" aria-label={t('admin.paymentRouter.currentAria')}>
            <div className="admin-config-kv-list" role="table">
              <div className="admin-config-kv-row" role="row">
                <span role="cell">{t('admin.paymentRouter.current')}</span>
                <code role="cell">{state.provider || '—'}</code>
              </div>
              <div className="admin-config-kv-row" role="row">
                <span role="cell">{t('admin.paymentRouter.strategy')}</span>
                <code role="cell">{state.strategy || '—'}</code>
              </div>
              <div className="admin-config-kv-row" role="row">
                <span role="cell">{t('admin.paymentRouter.configMap')}</span>
                <code role="cell">{state.configMap || '—'}</code>
              </div>
            </div>
          </section>

          <form className="admin-llm-form" onSubmit={onSubmit}>
            <div role="radiogroup" aria-label={t('admin.paymentRouter.selectLabel')}>
              <p className="admin-field-hint">{t('admin.paymentRouter.selectLabel')}</p>
              {providers.map((provider) => (
                <label className="admin-checkbox admin-payment-router-option" key={provider}>
                  <input
                    type="radio"
                    name="payment-router-provider"
                    value={provider}
                    checked={selection === provider}
                    onChange={() => setSelection(provider)}
                    disabled={saving}
                  />
                  <span>
                    {t(`admin.paymentRouter.provider.${provider}`)}
                    <small className="admin-field-hint">
                      {t(`admin.paymentRouter.provider.${provider}.detail`)}
                    </small>
                  </span>
                </label>
              ))}
            </div>
            <div className="admin-form-actions">
              <button
                type="submit"
                className="admin-primary-button"
                disabled={saving || !selection || selection === state.provider}
              >
                {saving ? t('admin.paymentRouter.saving') : t('admin.paymentRouter.save')}
              </button>
              <span className="admin-field-hint">{t('admin.paymentRouter.hotReloadHint')}</span>
            </div>
          </form>
          <p className="admin-field-hint">{t('admin.paymentRouter.testOnlyNote')}</p>
        </>
      ) : null}

      {!loading && !state && !error ? (
        <p className="admin-status">{t('admin.paymentRouter.notConfigured')}</p>
      ) : null}
    </div>
  );
}

function renderTokenStats({
  stats,
  loading,
  error,
  from,
  to,
  groupBy,
  setFrom,
  setTo,
  setGroupBy,
  onPreset,
  onSubmit,
}: {
  stats: AdminTokenStatsResponse | null;
  loading: boolean;
  error: string;
  from: string;
  to: string;
  groupBy: AdminTokenStatsGroupBy;
  setFrom: (value: string) => void;
  setTo: (value: string) => void;
  setGroupBy: (value: AdminTokenStatsGroupBy) => void;
  onPreset: (days: number) => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}) {
  const totals = stats?.totals;
  const cards = totals
    ? [
        { label: '调用次数', value: formatTokens(totals.calls) },
        { label: '成功 / 失败', value: `${formatTokens(totals.succeeded)} / ${formatTokens(totals.failed)}` },
        { label: 'Prompt tokens', value: formatTokens(totals.promptTokens) },
        { label: 'Completion tokens', value: formatTokens(totals.completionTokens) },
        { label: 'Cached tokens', value: formatTokens(totals.cachedTokens) },
        { label: '积分消耗', value: totals.credits },
      ]
    : [];
  return (
    <div className="admin-page admin-token-page">
      <header className="admin-page-header">
        <div>
          <h2>Token 统计</h2>
          <p className="admin-page-copy">
            直接聚合 <code>agent_runs</code>：调用次数、成功/失败、prompt/completion/cached tokens 与积分消耗。
          </p>
        </div>
      </header>

      <form className="admin-inline-form admin-token-filters" onSubmit={onSubmit}>
        <label>
          <span>From</span>
          <input type="date" value={from} onChange={(event) => setFrom(event.target.value)} />
        </label>
        <label>
          <span>To</span>
          <input type="date" value={to} onChange={(event) => setTo(event.target.value)} />
        </label>
        <label>
          <span>分组</span>
          <select
            value={groupBy}
            onChange={(event) => setGroupBy(event.target.value as AdminTokenStatsGroupBy)}
          >
            <option value="provider">provider</option>
            <option value="model">model</option>
            <option value="agent">agent</option>
          </select>
        </label>
        <button type="submit" className="admin-primary-button" disabled={loading}>
          <RefreshCw aria-hidden="true" size={16} />
          查询
        </button>
        <div className="admin-token-presets">
          <button type="button" className="admin-secondary-button" onClick={() => onPreset(1)}>今日</button>
          <button type="button" className="admin-secondary-button" onClick={() => onPreset(7)}>近 7 天</button>
          <button type="button" className="admin-secondary-button" onClick={() => onPreset(30)}>近 30 天</button>
        </div>
      </form>

      {loading ? <p className="admin-status">Loading token statistics</p> : null}
      {error ? <p className="admin-error">{error}</p> : null}

      {!loading && !error && totals ? (
        <section className="admin-stat-grid admin-token-totals" aria-label="Token totals">
          {cards.map((card) => (
            <article className="admin-stat-card" key={card.label}>
              <span>{card.label}</span>
              <strong>{card.value}</strong>
            </article>
          ))}
        </section>
      ) : null}

      {!loading && !error && stats && stats.items.length === 0 ? (
        <section className="admin-empty admin-config-empty" aria-label="Empty token stats">
          <Database aria-hidden="true" size={24} />
          <div>
            <h3>该时间范围没有 token 数据</h3>
            <p>没有数据时统计保持空态；发送一条 Agent 消息后再查询。</p>
          </div>
        </section>
      ) : null}

      {!loading && !error && stats && stats.items.length > 0 ? (
        <div className="admin-table" role="table" aria-label="Token stats table">
          <TableHeader
            className="admin-row-token"
            labels={['分组', '调用', '成功', '失败', 'Prompt', 'Completion', 'Cached', 'Total', '积分']}
          />
          {stats.items.map((item) => (
            <div className="admin-row admin-row-static admin-row-token" role="row" key={item.groupKey || 'unknown'}>
              <span role="cell"><code>{item.groupKey || '(unknown)'}</code></span>
              <span role="cell">{formatTokens(item.calls)}</span>
              <span role="cell">{formatTokens(item.succeeded)}</span>
              <span role="cell">{formatTokens(item.failed)}</span>
              <span role="cell">{formatTokens(item.promptTokens)}</span>
              <span role="cell">{formatTokens(item.completionTokens)}</span>
              <span role="cell">{formatTokens(item.cachedTokens)}</span>
              <span role="cell">{formatTokens(item.totalTokens)}</span>
              <span role="cell">{item.credits}</span>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function fallbackCopy(value: string) {
  const textarea = document.createElement('textarea');
  textarea.value = value;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  const copied = document.execCommand('copy');
  document.body.removeChild(textarea);
  if (!copied) {
    throw new Error('copy command failed');
  }
}
