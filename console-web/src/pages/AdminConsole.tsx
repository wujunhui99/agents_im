import { useEffect, useMemo, useRef, useState, type FormEvent, type RefObject } from 'react';
import { Copy, Database, Filter, Inbox, KeyRound, Mail, MessageSquareText, RefreshCw, Search, Settings2, ShieldAlert, Users, MessageCircle } from 'lucide-react';
import {
  createAdminApi,
  type AdminApi,
  type AdminAccountType,
  type AdminActivationFunnel,
  type AdminConversation,
  type AdminConversationMessagesResponse,
  type AdminConfigMapDetail,
  type AdminConfigMapSummary,
  type AdminDailyNewHumanUsers,
  type AdminDashboard,
  type AdminFeedback,
  type AdminSecretDetail,
  type AdminSecretSummary,
  type AdminTestAccountCreateResponse,
  type AdminUser,
  type AdminUserConversationsResponse,
  type AdminUserDetailResponse,
  type AdminUserFriendsResponse,
  type AdminUserSearchResponse,
} from '../api/admin';
import {
  createMailApi,
  type MailApi,
  type MailSummaryResponse,
} from '../api/agents';
import {
  createMediaApi,
  type MediaApi,
} from '../api/media';
import { MailInbox } from '../components/MailInbox';
import { getLocale, useI18n, type TFunction } from '../i18n';

type AdminView = 'dashboard' | 'conversation' | 'users' | 'mail' | 'feedback' | 'config';

type FeedbackAttachment = {
  mediaId: string;
  filename: string;
  sizeBytes?: number;
  contentType?: string;
};

type AdminConsoleProps = {
  adminApi?: AdminApi;
  mediaApi?: MediaApi;
  mailApi?: MailApi;
  /** 已登录管理员邮箱；仅用于侧栏账号展示。 */
  adminEmail?: string;
  /** 退出登录：清除控制台会话并返回登录页。 */
  onLogout?: () => void;
};

const navItems: Array<{ key: AdminView; labelKey: string }> = [
  { key: 'dashboard', labelKey: 'admin.nav.dashboard' },
  { key: 'conversation', labelKey: 'admin.nav.conversation' },
  { key: 'users', labelKey: 'admin.nav.users' },
  { key: 'mail', labelKey: 'admin.nav.mail' },
  { key: 'feedback', labelKey: 'admin.nav.feedback' },
  { key: 'config', labelKey: 'admin.nav.config' },
];

const CONVERSATION_ID_PLACEHOLDER = 'group:grp_... 或 single:hum_...:hum_...';

const userTypeOptions: Array<{ value: AdminAccountType | ''; label: string }> = [
  { value: '', label: 'All types' },
  { value: 'user', label: 'user' },
  { value: 'agent', label: 'agent' },
  { value: 'admin', label: 'admin' },
  { value: 'test', label: 'test' },
];

export function AdminConsole({ adminApi, mediaApi, mailApi, adminEmail, onLogout }: AdminConsoleProps) {
  const { t } = useI18n();
  const api = useMemo(() => adminApi ?? createAdminApi(), [adminApi]);
  const media = useMemo(() => mediaApi ?? createMediaApi(), [mediaApi]);
  const mail = useMemo(() => mailApi ?? createMailApi(), [mailApi]);
  const [activeView, setActiveView] = useState<AdminView>(() => initialAdminViewFromPath());
  const [dashboard, setDashboard] = useState<AdminDashboard | null>(null);
  const [dashboardLoading, setDashboardLoading] = useState(true);
  const [dashboardError, setDashboardError] = useState('');
  const [conversationID, setConversationID] = useState('');
  const [conversation, setConversation] = useState<AdminConversationMessagesResponse | null>(null);
  const [conversationLoading, setConversationLoading] = useState(false);
  const [conversationError, setConversationError] = useState('');
  const [userQuery, setUserQuery] = useState('');
  const [userType, setUserType] = useState<AdminAccountType | ''>('');
  const [userResults, setUserResults] = useState<AdminUserSearchResponse | null>(null);
  const [userDetail, setUserDetail] = useState<AdminUserDetailResponse | null>(null);
  const [userFriends, setUserFriends] = useState<AdminUserFriendsResponse | null>(null);
  const [userConversations, setUserConversations] = useState<AdminUserConversationsResponse | null>(null);
  const [userLoading, setUserLoading] = useState(false);
  const [userError, setUserError] = useState('');
  const [testAccountInput, setTestAccountInput] = useState('');
  const [testAccountDisplayName, setTestAccountDisplayName] = useState('');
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
  const [mailSummary, setMailSummary] = useState<MailSummaryResponse | null>(null);
  const [mailLoading, setMailLoading] = useState(false);
  const [mailError, setMailError] = useState('');
  const [mailLoaded, setMailLoaded] = useState(false);
  const [mailSelectedMailboxId, setMailSelectedMailboxId] = useState('');
  const configDetailRef = useRef<HTMLElement | null>(null);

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
    // 只在首屏按 URL 直达时触发；后续切 tab 由 switchView 懒加载。
  }, []);

  useEffect(() => {
    if (activeView === 'mail') {
      void loadMail();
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
    await loadUsers(userQuery, userType);
  }

  function changeUserType(accountType: AdminAccountType | '') {
    setUserType(accountType);
    void loadUsers(userQuery, accountType);
  }

  async function loadUsers(query: string, accountType: AdminAccountType | '') {
    setUserLoading(true);
    setUserError('');
    setUserDetail(null);
    setUserFriends(null);
    setUserConversations(null);
    try {
      const data = await api.searchUsers(query.trim(), accountType);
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
      });
      setTestAccountResult(data);
      setTestAccountInput('');
      setTestAccountDisplayName('');
      await loadUsers(userQuery, userType);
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
      void loadUsers('', userType);
    }
    if (view === 'mail' && !mailLoaded && !mailLoading) {
      void loadMail();
    }
    if (view === 'feedback' && !feedbackLoaded && !feedbackLoading) {
      void loadFeedback(feedbackStatusFilter);
    }
    if (view === 'config' && !configLoaded && !configLoading) {
      void loadConfig();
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

  async function loadMail() {
    setMailLoading(true);
    setMailError('');
    setMailSelectedMailboxId('');
    try {
      // Mailboxes are owned by the signed-in human account; read the human
      // summary directly without listing or selecting an Agent.
      const summary = await mail.getSummary();
      setMailSummary(summary);
      setMailLoaded(true);
    } catch (error) {
      setMailSummary(null);
      setMailError(errorMessage(error, t('admin.error.loadMail')));
    } finally {
      setMailLoading(false);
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
        {onLogout ? (
          <button type="button" className="admin-logout-button" onClick={onLogout}>
            {t('admin.action.logout')}
          </button>
        ) : null}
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
            userType,
            onTypeChange: changeUserType,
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
            testAccountResult,
            testAccountError,
            testAccountLoading,
            onCreateTestAccount: createTestAccount,
          })}
        {activeView === 'mail' &&
          renderMail({
            t,
            loading: mailLoading,
            error: mailError,
            loaded: mailLoaded,
            summary: mailSummary,
            accountEmail: adminEmail,
            onReload: loadMail,
            mailApi: mail,
            selectedMailboxId: mailSelectedMailboxId,
            onSelectMailbox: setMailSelectedMailboxId,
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
  const path = pathname.startsWith('/admin/')
    ? pathname.slice('/admin'.length)
    : pathname === '/admin'
      ? '/'
      : pathname;
  if (path === '/mail' || path.startsWith('/mail/')) {
    return 'mail';
  }
  if (path === '/feedback' || path.startsWith('/feedback/')) {
    return 'feedback';
  }
  if (path === '/config' || path.startsWith('/config/')) {
    return 'config';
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
  const dailyNewHumanUsers = dashboard.dailyNewHumanUsers ?? [];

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
      <DailyNewHumanUsersChart points={dailyNewHumanUsers} t={t} />
      <ActivationFunnelSection funnel={dashboard.activationFunnel} t={t} />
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

const DASHBOARD_DAILY_RANGES = [7, 14, 30] as const;
type DashboardDailyRange = (typeof DASHBOARD_DAILY_RANGES)[number];

function DailyNewHumanUsersChart({ points, t }: { points: AdminDailyNewHumanUsers[]; t: TFunction }) {
  const [range, setRange] = useState<DashboardDailyRange>(14);
  const visiblePoints = points.slice(-range);
  const todayCount = visiblePoints[visiblePoints.length - 1]?.count ?? 0;
  const rangeTotal = visiblePoints.reduce((sum, point) => sum + point.count, 0);
  const maxCount = visiblePoints.reduce((max, point) => Math.max(max, point.count), 0);
  const labelEvery = range === 7 ? 1 : range === 14 ? 2 : 5;

  return (
    <section className="admin-dashboard-daily" aria-labelledby="admin-daily-title">
      <div className="admin-dashboard-daily-header">
        <div>
          <h3 id="admin-daily-title">{t('admin.daily.title')}</h3>
          <p className="admin-daily-subtitle">{t('admin.daily.subtitle')}</p>
        </div>
        <div className="admin-daily-controls">
          <dl className="admin-daily-summary">
            <div>
              <dt>{t('admin.daily.today')}</dt>
              <dd>{formatCount(todayCount)}</dd>
            </div>
            <div>
              <dt>{t('admin.daily.rangeTotal')}</dt>
              <dd>{formatCount(rangeTotal)}</dd>
            </div>
          </dl>
          <div className="admin-daily-ranges" role="group" aria-label={t('admin.daily.rangeAria')}>
            {DASHBOARD_DAILY_RANGES.map((days) => (
              <button
                type="button"
                key={days}
                className="admin-daily-range"
                aria-pressed={range === days}
                onClick={() => setRange(days)}
              >
                {t(`admin.daily.range${days}`)}
              </button>
            ))}
          </div>
        </div>
      </div>
      {visiblePoints.length === 0 ? (
        <p className="admin-empty">{t('admin.daily.empty')}</p>
      ) : (
        <ol className="admin-daily-bars" aria-label={t('admin.daily.chartAria')}>
          {visiblePoints.map((point, index) => {
            const height = maxCount === 0 || point.count === 0 ? 0 : Math.max(6, Math.round((point.count / maxCount) * 100));
            const showDate = index % labelEvery === 0 || index === visiblePoints.length - 1;
            return (
              <li
                key={point.date}
                className="admin-daily-bar"
                role="img"
                title={`${point.date}: ${formatCount(point.count)}`}
                aria-label={t('admin.daily.barAria', { date: point.date, count: formatCount(point.count) })}
              >
                <span className="admin-daily-bar-value" aria-hidden="true">
                  {point.count > 0 ? formatCount(point.count) : ''}
                </span>
                <span className="admin-daily-bar-track" aria-hidden="true">
                  <span className="admin-daily-bar-fill" style={{ height: `${height}%` }} />
                </span>
                <span className="admin-daily-bar-date" aria-hidden="true">
                  {showDate ? point.date.slice(5) : ''}
                </span>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

const FUNNEL_STAGE_KEYS = ['signup', 'owns_agent', 'first_message', 'mailbox_claimed', 'first_inbound_email', 'activated'] as const;

function ActivationFunnelSection({ funnel, t }: { funnel?: AdminActivationFunnel; t: TFunction }) {
  if (!funnel || funnel.stages.length === 0) {
    return null;
  }
  const stageCount = (key: string) => funnel.stages.find((stage) => stage.key === key)?.count ?? 0;
  const signups = stageCount('signup');
  const rate = (count: number) => (signups > 0 ? `${Math.round((count / signups) * 100)}%` : '—');
  const channelLabel = (channel: AdminActivationFunnel['channels'][number]) => {
    const parts = [channel.signupOrigin, channel.utmSource, channel.utmMedium, channel.utmCampaign].filter(Boolean);
    return parts.length > 0 ? parts.join(' · ') : t('admin.funnel.unknown');
  };

  return (
    <section className="admin-dashboard-funnel" aria-labelledby="admin-funnel-title">
      <div className="admin-dashboard-funnel-header">
        <h3 id="admin-funnel-title">{t('admin.funnel.title')}</h3>
        <p className="admin-funnel-subtitle">{t('admin.funnel.subtitle', { days: String(funnel.windowDays) })}</p>
      </div>
      <div className="admin-funnel-stages" role="list" aria-label={t('admin.funnel.stagesAria')}>
        {FUNNEL_STAGE_KEYS.map((key) => (
          <article className="admin-stat-card admin-funnel-stage" role="listitem" key={key}>
            <span>{t(`admin.funnel.stage.${key}`)}</span>
            <strong>{formatCount(stageCount(key))}</strong>
            <small>{t('admin.funnel.rate', { rate: rate(stageCount(key)) })}</small>
          </article>
        ))}
      </div>
      {funnel.channels.length === 0 ? (
        <p className="admin-empty">{t('admin.funnel.empty')}</p>
      ) : (
        <div className="admin-table admin-funnel-table" role="table" aria-label={t('admin.funnel.channelsAria')}>
          <TableHeader
            className="admin-row-funnel"
            labels={[t('admin.funnel.col.channel'), ...FUNNEL_STAGE_KEYS.map((key) => t(`admin.funnel.stage.${key}`))]}
          />
          {funnel.channels.map((channel, index) => (
            <div
              className="admin-row admin-row-funnel"
              role="row"
              key={`${channel.signupOrigin ?? ''}-${channel.utmSource ?? ''}-${channel.utmMedium ?? ''}-${channel.utmCampaign ?? ''}-${index}`}
            >
              <span>{channelLabel(channel)}</span>
              <span>{formatCount(channel.signups)}</span>
              <span>{formatCount(channel.ownsAgent)}</span>
              <span>{formatCount(channel.firstMessage)}</span>
              <span>{formatCount(channel.mailboxClaimed)}</span>
              <span>{formatCount(channel.firstInboundEmail)}</span>
              <span>{formatCount(channel.activated)}</span>
            </div>
          ))}
        </div>
      )}
    </section>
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
  userType,
  onTypeChange,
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
  testAccountResult,
  testAccountError,
  testAccountLoading,
  onCreateTestAccount,
}: {
  t: TFunction;
  userQuery: string;
  setUserQuery: (value: string) => void;
  userType: AdminAccountType | '';
  onTypeChange: (value: AdminAccountType | '') => void;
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
          <p className="admin-page-copy">按 email 或 public user id（hum_...）查询，可按账号类型筛选；展示的 user id 一律是 public id。</p>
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
        <label className="admin-type-field">
          <span>Type</span>
          <select
            className="admin-select-control"
            value={userType}
            onChange={(event) => onTypeChange(event.target.value as AdminAccountType | '')}
          >
            {userTypeOptions.map((option) => (
              <option value={option.value} key={option.value || 'all'}>
                {option.label}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" className="admin-primary-button">
          <Search aria-hidden="true" size={16} />
          Search users
        </button>
      </form>
      <section className="admin-detail-panel" role="region" aria-label="Create test account">
        <h3>Create test account</h3>
        <p className="admin-hint">
          按 email 创建测试账户：可填完整邮箱，或只填名称（服务端补成 &lt;name&gt;@test.local）。测试账户通过邮箱验证码登录，需使用可收信的邮箱；密码登录已移除。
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
          <button type="submit" className="admin-primary-button" disabled={testAccountLoading}>
            <Users aria-hidden="true" size={16} />
            {testAccountLoading ? 'Creating…' : 'Create test account'}
          </button>
        </form>
        {testAccountError && <p className="admin-error">{testAccountError}</p>}
        {testAccountResult && (
          <dl className="admin-definition-grid" aria-label="Test account details">
            <dt>Email</dt>
            <dd>{testAccountResult.user.email}</dd>
            <dt>User ID</dt>
            <dd><code>{testAccountResult.user.userId}</code></dd>
            <dt>Status</dt>
            <dd>{testAccountResult.alreadyExisted ? '已存在的测试账户' : '新建成功'}</dd>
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
            labels={['Display name', 'Email', 'User ID', 'Type', 'Source', 'Profile', 'Created / Updated']}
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
              <span>{acquisitionSummary(user)}</span>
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
            <dt>Signup origin</dt>
            <dd>{userDetail.user.signupOrigin || 'Unknown'}</dd>
            <dt>UTM source</dt>
            <dd>{userDetail.user.utmSource || 'Unknown'}</dd>
            <dt>UTM medium</dt>
            <dd>{userDetail.user.utmMedium || 'Unknown'}</dd>
            <dt>UTM campaign</dt>
            <dd>{userDetail.user.utmCampaign || 'Unknown'}</dd>
            <dt>UTM content</dt>
            <dd>{userDetail.user.utmContent || '—'}</dd>
            <dt>UTM term</dt>
            <dd>{userDetail.user.utmTerm || '—'}</dd>
            <dt>Referrer</dt>
            <dd>{userDetail.user.referrer || '—'}</dd>
            <dt>Internal/test</dt>
            <dd>{userDetail.user.internal ? 'Yes (excluded from activation funnel)' : 'No'}</dd>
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
            {feedbackMcpSourceLabel(selectedFeedback.clientMeta) ? (
              <>
                <dt>来源</dt>
                <dd>{feedbackMcpSourceLabel(selectedFeedback.clientMeta)}</dd>
                {typeof selectedFeedback.clientMeta?.trace_id === 'string' && selectedFeedback.clientMeta.trace_id ? (
                  <>
                    <dt>Trace ID</dt>
                    <dd><code>{selectedFeedback.clientMeta.trace_id}</code></dd>
                  </>
                ) : null}
              </>
            ) : null}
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

function feedbackMcpSourceLabel(meta: Record<string, unknown> | undefined): string {
  if (meta?.source !== 'mcp') {
    return '';
  }
  const product = meta.product === 'mail' ? 'Agent Mail' : meta.product === 'im' ? 'Agents IM' : '';
  const surface = meta.surface === 'mail' ? 'mail endpoint' : meta.surface === 'im' ? 'im endpoint' : '';
  const parts = ['MCP', product, surface].filter(Boolean);
  return parts.length > 0 ? parts.join(' · ') : 'MCP';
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

function acquisitionSummary(user: AdminUser) {
  const parts = [user.internal ? 'internal/test' : '', user.signupOrigin, user.utmSource, user.utmCampaign].filter(Boolean);
  return parts.length > 0 ? parts.join(' · ') : '—';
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

function renderMail({
  t,
  loading,
  error,
  loaded,
  summary,
  accountEmail,
  onReload,
  mailApi,
  selectedMailboxId,
  onSelectMailbox,
}: {
  t: TFunction;
  loading: boolean;
  error: string;
  loaded: boolean;
  summary: MailSummaryResponse | null;
  accountEmail?: string;
  onReload: () => void;
  mailApi: MailApi;
  selectedMailboxId: string;
  onSelectMailbox: (mailboxId: string) => void;
}) {
  const mailboxes = summary?.mailboxes ?? [];
  const quota = summary?.quota ?? null;
  const selectedMailbox = mailboxes.find((mailbox) => mailbox.id === selectedMailboxId) ?? null;
  const accountLabel = accountEmail || t('admin.mail.accountFallback');

  return (
    <div className="admin-page admin-mail-page">
      <header className="admin-page-header">
        <div>
          <h2>{t('admin.page.mail')}</h2>
          <p className="admin-page-copy">{t('admin.mail.copy')}</p>
        </div>
        <div className="admin-mail-actions">
          <button type="button" className="admin-secondary-button" onClick={() => void onReload()} disabled={loading}>
            <RefreshCw aria-hidden="true" size={16} />
            {t('admin.mail.refresh')}
          </button>
        </div>
      </header>
      {loading ? <p className="admin-status">{t('admin.mail.loading')}</p> : null}
      {error ? <p className="admin-error" role="alert">{error}</p> : null}
      {!loading && loaded && summary ? (
        <section className="admin-detail-panel" aria-label={t('admin.mail.accountSummaryAria')}>
          <h3>
            <Mail aria-hidden="true" size={18} />
            {' '}
            {accountLabel}
          </h3>
          {mailboxes.length === 0 ? (
            <p className="admin-empty">{t('admin.mail.emptyMailboxes')}</p>
          ) : (
            <div className="admin-table" role="table" aria-label={t('admin.mail.mailboxesAria')}>
              <TableHeader
                className="admin-row-mailbox"
                labels={[
                  t('admin.mail.colAddress'),
                  t('admin.mail.colDomain'),
                  t('admin.mail.colStatus'),
                  t('admin.mail.colPrimary'),
                  t('admin.mail.colFree'),
                  t('admin.mail.colCreated'),
                ]}
              />
              {mailboxes.map((mailbox, index) => {
                const key = mailbox.id || mailbox.address || String(index);
                const cells = (
                  <>
                    <span role="cell">{mailbox.address || '—'}</span>
                    <span role="cell">{mailbox.domain || '—'}</span>
                    <span role="cell">{mailbox.status || '—'}</span>
                    <span role="cell">{booleanText(mailbox.is_primary, t)}</span>
                    <span role="cell">{booleanText(mailbox.is_free, t)}</span>
                    <span role="cell">{mailbox.created_at || '—'}</span>
                  </>
                );
                if (!mailbox.id) {
                  return (
                    <div className="admin-row-static admin-row-mailbox" role="row" key={key}>
                      {cells}
                    </div>
                  );
                }
                const mailboxId = mailbox.id;
                const selected = selectedMailboxId === mailboxId;
                return (
                  <button
                    type="button"
                    className={`admin-row admin-row-mailbox${selected ? ' admin-row-selected' : ''}`}
                    key={key}
                    onClick={() => onSelectMailbox(mailboxId)}
                    aria-label={t('admin.mail.openMailbox', { address: mailbox.address || mailboxId })}
                    aria-pressed={selected}
                  >
                    {cells}
                  </button>
                );
              })}
            </div>
          )}
          <div className="admin-mail-quota" role="region" aria-label={t('admin.mail.quotaAria')}>
            <h4>{t('admin.mail.quotaTitle')}</h4>
            {quota ? (
              <dl className="admin-definition-grid">
                <dt>{t('admin.mail.quotaBase')}</dt>
                <dd>{formatCount(quota.base_quantity ?? 0)}</dd>
                <dt>{t('admin.mail.quotaPurchased')}</dt>
                <dd>{formatCount(quota.purchased_quantity ?? 0)}</dd>
                <dt>{t('admin.mail.quotaUsed')}</dt>
                <dd>{formatCount(quota.used_quantity ?? 0)}</dd>
                <dt>{t('admin.mail.quotaAvailable')}</dt>
                <dd>{formatCount(quota.available_quantity ?? 0)}</dd>
              </dl>
            ) : (
              <p className="admin-empty">{t('admin.mail.quotaEmpty')}</p>
            )}
          </div>
        </section>
      ) : null}
      {!loading && loaded && summary && selectedMailbox && selectedMailbox.id ? (
        <MailInbox
          key={selectedMailbox.id}
          api={mailApi}
          mailbox={{ ...selectedMailbox, id: selectedMailbox.id }}
          onClose={() => onSelectMailbox('')}
        />
      ) : null}
    </div>
  );
}

function booleanText(value: boolean | undefined, t: TFunction) {
  if (value === true) {
    return t('admin.mail.yes');
  }
  if (value === false) {
    return t('admin.mail.no');
  }
  return '—';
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
