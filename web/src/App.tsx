// ci: verify UAT web pipeline after runner fixes.
import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type ReactNode,
} from 'react';
import { Contact, MessageCircle, ShieldCheck, UserRound } from 'lucide-react';
import { AuthProvider, KICKED_SESSION_MESSAGE, useAuth } from './auth/AuthContext';
import { PasskeyLoginPrompt } from './components/PasskeyLoginPrompt';
import { navigateBackAfterLogin } from './auth/returnTo';
import type { AuthUser } from './auth/session';
import { createAdminApi } from './api/admin';
import { fetchFeatureFlags } from './api/features';
import { ApiError, createApiClient } from './api/client';
import { createContactsApi, type ContactsApi } from './api/contacts';
import { createCreditApi } from './api/credit';
import { createFeedbackApi, type SubmitFeedbackRequest } from './api/feedback';
import { createGroupsApi, type Group, type GroupsApi } from './api/groups';
import { createMediaApi, type MediaApi } from './api/media';
import { createMomentsApi, type MomentsApi } from './api/moments';
import { createMessageApi, type MessageApi } from './api/messages';
import { createOrganizationsApi } from './api/organizations';
import { createUserApi, type UserApi, type UserProfile, type UserProfilePatch } from './api/user';
import type { WebSocketFactory } from './api/websocketClient';
import { isFullPageRoute, navigateTo, tabForRoute, useAppRoute, type AppRoute, type TopLevelTab } from './app/routing';
import ContactsPage, { friendshipToUserProfile, isAcceptedFriendship } from './components/ContactsPage';
import { DesktopRail } from './components/DesktopRail';
import { WorkspaceSwitcher } from './components/WorkspaceSwitcher';
import { Avatar } from './components/ui/Avatar';
import { ConfirmDialog } from './components/ui/ConfirmDialog';
import { PasswordField } from './components/ui/TextField';
import { Button } from './components/ui/Button';
import { TabBar, type TabDefinition } from './components/ui/TabBar';
import { TopBar } from './components/ui/TopBar';
import { TextField } from './components/ui/TextField';
import { ToastProvider, useToast } from './components/ui/ToastProvider';
import { MessagesPage } from './features/messages/MessagesPage';
import { OAuthButton } from './components/OAuthButtons';
import { AgentAuthPage } from './pages/AgentAuthPage';
import { CreditLedgerPage } from './pages/CreditLedgerPage';
import { useCreditTopUp } from './features/credit/useCreditTopUp';
import { GitHubCompletePage } from './pages/GitHubCompletePage';
import { GoogleCompletePage } from './pages/GoogleCompletePage';
import { MePage } from './pages/MePage';
import { OrganizationsPage, type OrganizationContext } from './pages/OrganizationsPage';
import { useI18n, type TFunction } from './i18n';
import { uploadAvatarForProfile } from './utils/avatarUpload';
import { isPasskeyCancelled, isPasskeySupported } from './utils/passkey';
import { emailHandle } from './utils/profileDisplay';
import { maskEmail } from './utils/time';
import {
  buildSendMessageRequest,
  contactMatchesQuery,
  installWebMcp,
  type WebMcpAppState,
  type WebMcpContact,
  type WebMcpTab,
} from './webmcp';

type TabKey = TopLevelTab;

// Route-level code splitting: the admin console, feedback and moments pages are
// not on the first-paint path.
const AdminConsole = lazy(() => import('./pages/AdminConsole').then((module) => ({ default: module.AdminConsole })));
const FeedbackPage = lazy(() => import('./pages/FeedbackPage').then((module) => ({ default: module.FeedbackPage })));
const MomentsPage = lazy(() => import('./pages/MomentsPage').then((module) => ({ default: module.MomentsPage })));

type AppProps = {
  initialUser?: UserProfile;
  userApi?: UserApi;
  webSocketUrl?: string;
  webSocketToken?: string;
  webSocketFactory?: WebSocketFactory;
};

function App(props: AppProps) {
  return (
    <ToastProvider>
      <AuthProvider>
        <AuthGate {...props} />
      </AuthProvider>
    </ToastProvider>
  );
}

function RouteFallback() {
  const { t } = useI18n();
  return (
    <div className="route-fallback" role="status">
      {t('common.action.loading')}
    </div>
  );
}

function AuthGate(props: AppProps) {
  const { t } = useI18n();
  const { authPrompt, handleAuthFailure, session } = useAuth();
  const adminApiClient = useMemo(
    () =>
      createApiClient({
        getToken: () => session?.token,
        onAuthFailure: handleAuthFailure,
      }),
    [handleAuthFailure, session?.token],
  );
  const adminApi = useMemo(() => createAdminApi(adminApiClient), [adminApiClient]);
  const adminMediaApi = useMemo(() => createMediaApi(adminApiClient), [adminApiClient]);

  if (isAdminRoute()) {
    if (!session || session.user.accountType !== 'admin') {
      return <AuthPage prompt={session ? t('auth.admin.prompt') : authPrompt} adminMode />;
    }
    return (
      <Suspense fallback={<RouteFallback />}>
        <AdminConsole adminApi={adminApi} mediaApi={adminMediaApi} adminEmail={session.user.email} />
      </Suspense>
    );
  }

  if (isAgentRoute()) {
    if (session) {
      return <AuthenticatedApp {...props} authUser={session.user} />;
    }
    return <AgentAuthPage />;
  }

  if (isGoogleCompleteRoute()) {
    return <GoogleCompletePage />;
  }

  if (isGitHubCompleteRoute()) {
    return <GitHubCompletePage />;
  }

  if (!session) {
    return <AuthPage prompt={authPrompt} />;
  }

  return (
    <>
      <AuthenticatedApp {...props} authUser={session.user} />
      <PasskeyLoginPrompt />
    </>
  );
}

type AuthenticatedAppProps = AppProps & {
  authUser: AuthUser;
};

function AuthenticatedApp({ authUser, initialUser, userApi, webSocketUrl, webSocketToken, webSocketFactory }: AuthenticatedAppProps) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const { route, navigate } = useAppRoute();
  const tabs: TabDefinition<TabKey>[] = useMemo(
    () => [
      { key: 'messages', label: t('nav.messages'), icon: MessageCircle },
      { key: 'contacts', label: t('nav.contacts'), icon: Contact },
      { key: 'me', label: t('nav.me'), icon: UserRound },
    ],
    [t],
  );
  const [lastTab, setLastTab] = useState<TabKey>('messages');
  const [mountedTabs, setMountedTabs] = useState<Set<TabKey>>(() => new Set(['messages']));
  const [currentUser, setCurrentUser] = useState<UserProfile>(() => initialUser ?? userProfileFromAuth(authUser));
  const [startChatSignal] = useState(0);
  const [pendingChatProfile, setPendingChatProfile] = useState<UserProfile | null>(null);
  const [pendingGroup, setPendingGroup] = useState<Group | null>(null);
  const [organizationContext, setOrganizationContext] = useState<OrganizationContext | null>(() => readOrganizationContext());
  const [pendingConversationId, setPendingConversationId] = useState<string | null>(null);
  const [logoutConfirmOpen, setLogoutConfirmOpen] = useState(false);
  // Latest state for WebMCP tools. Tools read this ref instead of closing over
  // React state, so navigating never re-registers tools or loses the binding.
  const webMcpStateRef = useRef<WebMcpAppState>({
    tab: 'messages',
    user_id: currentUser.user_id,
    conversation_id: null,
  });

  // Canonicalise the root URL to the real primary tab so browser back from a
  // full-page route returns to `/messages` (or the tab the user came from).
  useEffect(() => {
    if (window.location.pathname === '/') {
      const target = `/chats${window.location.search}`;
      window.history.replaceState({ path: target }, '', target);
      window.dispatchEvent(new PopStateEvent('popstate'));
    }
  }, []);

  const routeTab = tabForRoute(route);
  const activeTab: TabKey = routeTab ?? lastTab;
  webMcpStateRef.current = {
    tab: activeTab,
    user_id: currentUser.user_id,
    // Conversation state is owned by MessagesPage; preserve the last report so
    // a parent render never rolls an immediate tool update back to null.
    conversation_id: webMcpStateRef.current.conversation_id,
  };

  const { handleAuthFailure, session, logout, updateSessionUser } = useAuth();
  const effectiveUserApi = useMemo(
    () =>
      userApi ??
      createUserApi(
        createApiClient({
          getToken: () => session?.token,
          onAuthFailure: handleAuthFailure,
        }),
      ),
    [handleAuthFailure, session?.token, userApi],
  );
  const authedApiClient = useMemo(
    () =>
      createApiClient({
        getToken: () => session?.token,
        onAuthFailure: handleAuthFailure,
      }),
    [handleAuthFailure, session?.token],
  );
  const messageApi = useMemo(() => createMessageApi(authedApiClient), [authedApiClient]);
  const feedbackApi = useMemo(() => createFeedbackApi(authedApiClient), [authedApiClient]);
  const mediaApi = useMemo(() => createMediaApi(authedApiClient), [authedApiClient]);
  const momentsApi = useMemo(() => createMomentsApi(authedApiClient), [authedApiClient]);
  const contactsApi = useMemo(() => createContactsApi(authedApiClient), [authedApiClient]);
  const groupsApi = useMemo(() => createGroupsApi(authedApiClient), [authedApiClient]);
  const organizationsApi = useMemo(() => createOrganizationsApi(authedApiClient), [authedApiClient]);
  const creditApi = useMemo(() => createCreditApi(authedApiClient), [authedApiClient]);
  const creditTopUp = useCreditTopUp({ profile: currentUser });
  const adminApi = useMemo(() => createAdminApi(authedApiClient), [authedApiClient]);
  const activeWebSocketToken = webSocketToken ?? session?.token;
  const handleWebSocketAuthFailure = useCallback(() => {
    handleAuthFailure({ token: activeWebSocketToken ?? null });
  }, [activeWebSocketToken, handleAuthFailure]);

  const navigateTab = useCallback(
    (nextTab: TabKey) => {
      navigate({ name: nextTab });
    },
    [navigate],
  );

  // Keep the last tab for full-page routes (moments/feedback/credit/orgs).
  useEffect(() => {
    if (routeTab) {
      setLastTab(routeTab);
      setMountedTabs((current) => (current.has(routeTab) ? current : new Set(current).add(routeTab)));
    }
  }, [routeTab]);

  // 浏览器标题随路由与语言变化，便于多标签页/自动化区分当前页面。
  useEffect(() => {
    const label =
      route.name === 'feedback'
        ? t('me.feedback.title')
        : route.name === 'credit'
          ? t('me.credit.title')
          : route.name === 'moments'
            ? t('moments.title')
            : route.name === 'organizations'
              ? t('organizations.page.aria')
              : t(`nav.${activeTab}`);
    document.title = `${label} · ${t('common.app.name')}`;
  }, [activeTab, route.name, t]);

  // Global connectivity state: the shell reports offline/online once instead
  // of leaving stale status text on every page.
  useEffect(() => {
    function handleOffline() {
      showToast({ message: t('common.status.offline'), tone: 'error', duration: 5000 });
    }
    function handleOnline() {
      showToast({ message: t('common.status.online'), tone: 'success' });
    }
    window.addEventListener('offline', handleOffline);
    window.addEventListener('online', handleOnline);
    return () => {
      window.removeEventListener('offline', handleOffline);
      window.removeEventListener('online', handleOnline);
    };
  }, [showToast, t]);

  const handleConversationChange = useCallback((conversationId: string | null) => {
    webMcpStateRef.current = { ...webMcpStateRef.current, conversation_id: conversationId };
  }, []);

  const clearPendingConversation = useCallback(() => {
    setPendingConversationId(null);
  }, []);

  // WebMCP 只在显式开关（env / ?webmcp=test / localStorage）命中时注册；
  // 生产构建默认 no-op。context 全部通过参数注入，本模块不持有全局状态。
  useEffect(() => {
    if (isAdminRoute()) {
      return undefined;
    }
    const navigateToolTab = (tab: WebMcpTab) => {
      webMcpStateRef.current = { ...webMcpStateRef.current, tab };
      if (tab === 'organizations') {
        navigate({ name: 'organizations' });
        return;
      }
      if (tab === 'discover') {
        navigate({ name: 'moments' });
        return;
      }
      navigate({ name: tab });
    };
    const installation = installWebMcp({
      context: {
        getState: () => ({
          tab: webMcpStateRef.current.tab,
          user_id: webMcpStateRef.current.user_id,
          conversation_id: webMcpStateRef.current.conversation_id,
        }),
        switchTab: (tab: WebMcpTab) => {
          navigateToolTab(tab);
        },
        openConversation: (conversationId: string) => {
          webMcpStateRef.current = { ...webMcpStateRef.current, conversation_id: conversationId };
          setPendingConversationId(conversationId);
          navigate({ name: 'messages', conversationId });
        },
        sendMessage: async ({ conversationId, content }) => {
          const response = await messageApi.sendMessage(
            buildSendMessageRequest({
              conversationId,
              currentUserId: webMcpStateRef.current.user_id,
              content,
            }),
          );
          return {
            conversation_id: response.message.conversationId,
            message_id: response.message.serverMsgId,
            seq: typeof response.message.seq === 'number' ? response.message.seq : null,
            deduplicated: response.deduplicated,
          };
        },
        searchContacts: async (query: string) => {
          const response = await contactsApi.listFriends();
          const matches: WebMcpContact[] = [];
          for (const friendship of response.friends) {
            if (!isAcceptedFriendship(friendship)) {
              continue;
            }
            const profile = friendshipToUserProfile(friendship);
            if (!contactMatchesQuery(profile, query)) {
              continue;
            }
            matches.push({
              user_id: profile.user_id,
              display_name: profile.display_name || profile.name || profile.user_id,
              ...(profile.email ? { email: profile.email } : {}),
              ...(profile.account_type ? { account_type: profile.account_type } : {}),
            });
            if (matches.length >= 20) {
              break;
            }
          }
          return matches;
        },
      },
    });
    return () => installation.dispose();
  }, [contactsApi, messageApi, navigate]);

  async function updateProfile(patch: UserProfilePatch) {
    const updatedUser = await effectiveUserApi.patchCurrentUser(patch);
    setCurrentUser(updatedUser);
    updateSessionUser(authUserFromProfile(updatedUser));
  }

  async function uploadAvatar(file: File) {
    const updatedUser = await uploadAvatarForProfile({
      file,
      mediaApi,
      userApi: effectiveUserApi,
    });
    setCurrentUser(updatedUser);
    updateSessionUser(authUserFromProfile(updatedUser));
    return updatedUser;
  }

  function openChatFromContact(profile: UserProfile) {
    setPendingChatProfile({ ...profile });
    navigate({ name: 'messages' });
  }

  const selectOrganization = useCallback((next: OrganizationContext | null) => {
    setOrganizationContext(next);
    persistOrganizationContext(next);
  }, []);

  const handleLogout = useCallback(() => {
    // 组织上下文是本地查询范围，不写 JWT；退出登录时清掉，避免下一个账号继承。
    selectOrganization(null);
    logout();
  }, [logout, selectOrganization]);

  function openGroupFromContact(group: Group) {
    setPendingGroup({ ...group });
    navigate({ name: 'messages' });
  }

  // Stable callbacks: the pending-signal effects depend on them, so a new
  // identity every render would re-run handleStartChat and loop.
  const clearPendingChatProfile = useCallback(() => {
    setPendingChatProfile(null);
  }, []);

  const clearPendingGroup = useCallback(() => {
    setPendingGroup(null);
  }, []);

  const closeFullPage = useCallback(
    (fallback: AppRoute = { name: 'messages' }) => {
      const historyState = window.history.state as { path?: unknown } | null;
      if (historyState && typeof historyState.path === 'string') {
        window.history.back();
        return;
      }
      navigate(fallback, { replace: true });
    },
    [navigate],
  );

  if (isAdminRoute()) {
    return (
      <Suspense fallback={<RouteFallback />}>
        <AdminConsole adminApi={adminApi} adminEmail={session?.user.email} />
      </Suspense>
    );
  }

  const workspaceSwitcher = (variant: 'rail' | 'compact') => (
    <WorkspaceSwitcher
      organizationsApi={organizationsApi}
      context={organizationContext}
      onSelect={selectOrganization}
      onOpenManager={() => navigate({ name: 'organizations' })}
      variant={variant}
    />
  );

  const rail = (
    <DesktopRail
      tabs={tabs}
      activeTab={activeTab}
      onNavigate={navigateTab}
      workspace={workspaceSwitcher('rail')}
      onOpenMoments={() => navigate({ name: 'moments' })}
      momentsActive={route.name === 'moments'}
      userLabel={currentUser.display_name || currentUser.name || emailHandle(currentUser.email)}
      userAvatarUrl={currentUser.avatar_url}
      onOpenMe={() => navigate({ name: 'me' })}
    />
  );

  if (isFullPageRoute(route)) {
    const fullPage = renderFullPage({
      route,
      t,
      currentUser,
      momentsApi,
      mediaApi,
      feedbackApi,
      creditApi,
      organizationsApi,
      organizationContext,
      selectOrganization,
      close: closeFullPage,
    });
    if (fullPage) {
      return (
        <main className="app-shell" aria-label={t('common.app.frameAria')}>
          <div className={`app-frame${route.name === 'moments' ? ' app-frame-chat' : ''}`}>
            {rail}
            <section className="phone-frame">
              <TopBar title={fullPage.title} onBack={fullPage.onBack} />
              <section className="content-area full-page-content">{fullPage.content}</section>
            </section>
          </div>
        </main>
      );
    }
  }

  const conversationOpen = route.name === 'messages' && Boolean(route.conversationId);

  return (
    <main className="app-shell" aria-label={t('common.app.frameAria')}>
      <div className={`app-frame${conversationOpen ? ' app-frame-chat' : ''}`}>
        {rail}
        <section className="phone-frame">
          <section className="content-area">
            {tabs.map((tab) => {
              const isActive = tab.key === activeTab;
              if (!isActive && !mountedTabs.has(tab.key)) {
                return null;
              }

              return (
                <section
                  className={`tab-panel tab-panel-${tab.key} ${isActive ? 'tab-panel-active' : 'tab-panel-inactive'}`}
                  data-active={isActive ? 'true' : 'false'}
                  role="tabpanel"
                  id={`tabpanel-${tab.key}`}
                  aria-labelledby={`tab-${tab.key}`}
                  aria-label={tab.label}
                  aria-hidden={isActive ? undefined : true}
                  inert={isActive ? undefined : true}
                  hidden={!isActive}
                  key={tab.key}
                >
                  {renderPage({
                    t,
                    tab: tab.key,
                    currentUser,
                    updateProfile,
                    handleLogout,
                    requestLogoutConfirm: () => setLogoutConfirmOpen(true),
                    userApi: effectiveUserApi,
                    contactsApi,
                    groupsApi,
                    messageApi,
                    mediaApi,
                    uploadAvatar,
                    feedbackApi,
                    creditApi,
                    creditTopUp,
                    webSocketUrl,
                    activeWebSocketToken,
                    webSocketFactory,
                    handleWebSocketAuthFailure,
                    startChatSignal,
                    pendingChatProfile,
                    pendingGroup,
                    clearPendingChatProfile,
                    clearPendingGroup,
                    openChatFromContact,
                    openGroupFromContact,
                    organizationsApi,
                    organizationContext,
                    selectOrganization,
                    pendingConversationId,
                    clearPendingConversation,
                    handleConversationChange,
                    momentsApi,
                    conversationId: route.name === 'messages' ? route.conversationId ?? null : null,
                    onConversationSelect: (conversationId) =>
                      navigate({ name: 'messages', conversationId }, { replace: conversationId === null }),
                    onOpenMoments: () => navigate({ name: 'moments' }),
                    workspaceSwitcher: workspaceSwitcher('compact'),
                  })}
                </section>
              );
            })}
          </section>

          <TabBar tabs={tabs} activeTab={activeTab} onChange={navigateTab} />
        </section>
      </div>
      <ConfirmDialog
        open={logoutConfirmOpen}
        title={t('me.logout.confirmTitle')}
        description={t('me.logout.confirmBody')}
        confirmLabel={t('me.logout.confirm')}
        cancelLabel={t('me.logout.cancel')}
        closeLabel={t('common.action.close')}
        destructive
        onConfirm={() => {
          setLogoutConfirmOpen(false);
          handleLogout();
        }}
        onClose={() => setLogoutConfirmOpen(false)}
      />
    </main>
  );
}

type FullPageResult = {
  title: string;
  onBack: () => void;
  content: ReactNode;
};

function renderFullPage({
  route,
  t,
  currentUser,
  momentsApi,
  mediaApi,
  feedbackApi,
  creditApi,
  organizationsApi,
  organizationContext,
  selectOrganization,
  close,
}: {
  route: AppRoute;
  t: TFunction;
  currentUser: UserProfile;
  momentsApi: MomentsApi;
  mediaApi: MediaApi;
  feedbackApi: ReturnType<typeof createFeedbackApi>;
  creditApi: ReturnType<typeof createCreditApi>;
  organizationsApi: ReturnType<typeof createOrganizationsApi>;
  organizationContext: OrganizationContext | null;
  selectOrganization: (context: OrganizationContext | null) => void;
  close: (fallback?: AppRoute) => void;
}): FullPageResult | null {
  if (route.name === 'moments') {
    return {
      title: t('moments.title'),
      onBack: () => close({ name: 'messages' }),
      content: (
        <Suspense fallback={<RouteFallback />}>
          <MomentsPage currentUser={currentUser} momentsApi={momentsApi} mediaApi={mediaApi} />
        </Suspense>
      ),
    };
  }
  if (route.name === 'feedback') {
    return {
      title: t('me.feedback.title'),
      onBack: () => close({ name: 'me' }),
      content: (
        <Suspense fallback={<RouteFallback />}>
          <FeedbackPage
            mediaApi={mediaApi}
            onSubmitFeedback={(request: SubmitFeedbackRequest) =>
              feedbackApi.submitFeedback(request).then(() => undefined)
            }
          />
        </Suspense>
      ),
    };
  }
  if (route.name === 'credit') {
    return {
      title: t('me.credit.title'),
      onBack: () => close({ name: 'me' }),
      content: <CreditLedgerPage profile={currentUser} creditApi={creditApi} />,
    };
  }
  if (route.name === 'organizations') {
    return {
      title: t('organizations.page.aria'),
      onBack: () => close({ name: 'messages' }),
      content: (
        <OrganizationsPage
          api={organizationsApi}
          context={organizationContext}
          onSelectOrganization={selectOrganization}
        />
      ),
    };
  }
  return null;
}

// ── Authentication page ────────────────────────────────────────────────────

type AuthMode = 'login' | 'register' | 'reset';
type AuthFieldErrors = Partial<Record<'email' | 'code' | 'displayName' | 'password' | 'confirmPassword' | 'terms', string>>;

export function AuthPage({ prompt = '', adminMode = false }: { prompt?: string; adminMode?: boolean }) {
  const { t, translateError } = useI18n();
  const { showToast } = useToast();
  const {
    login,
    register,
    requestRegistrationEmailCode,
    sendLoginEmailCode,
    loginWithEmailCode,
    loginWithPasskey,
    resetPasswordWithEmailCode,
  } = useAuth();
  const [mode, setMode] = useState<AuthMode>('login');
  const [loginMethod, setLoginMethod] = useState<'password' | 'email-code'>('password');
  const [email, setEmail] = useState('');
  const [emailVerificationCode, setEmailVerificationCode] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [acceptedTerms, setAcceptedTerms] = useState(false);
  const [error, setError] = useState('');
  const [fieldErrors, setFieldErrors] = useState<AuthFieldErrors>({});
  const [emailCodeFeedback, setEmailCodeFeedback] = useState<{ kind: 'error' | 'success'; message: string } | null>(null);
  const [sendingEmailCode, setSendingEmailCode] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [resendIn, setResendIn] = useState(0);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [passkeyEnabled, setPasskeyEnabled] = useState(false);
  const [resetSuccess, setResetSuccess] = useState(false);
  const [resetRequested] = useState(() => {
    try {
      return window.sessionStorage.getItem('agents-im.auth.reset-requested') === '1';
    } catch {
      return false;
    }
  });
  useEffect(() => {
    if (!resetRequested) {
      return;
    }
    try {
      window.sessionStorage.removeItem('agents-im.auth.reset-requested');
    } catch {
      // Ignore storage failures; the reset page still opened once.
    }
    setMode('reset');
  }, [resetRequested]);
  const isRegister = !adminMode && mode === 'register';
  const isReset = !adminMode && mode === 'reset';
  const isEmailCodeLogin = !adminMode && mode === 'login' && loginMethod === 'email-code';
  const canSubmitRegister =
    email.trim() !== '' &&
    emailVerificationCode.trim().length === 6 &&
    displayName.trim() !== '' &&
    password !== '';
  const canSubmitEmailCodeLogin = email.trim() !== '' && /^\d{6}$/.test(emailVerificationCode.trim());
  const isSubmitDisabled =
    submitting ||
    (isRegister && (!canSubmitRegister || !acceptedTerms)) ||
    (isEmailCodeLogin && !canSubmitEmailCodeLogin) ||
    (isReset && (!canSubmitEmailCodeLogin || !password || !confirmPassword));
  const codeButtonLabel = sendingEmailCode
    ? t('auth.action.sending')
    : resendIn > 0
      ? t('auth.action.resendIn', { seconds: resendIn })
      : isReset
        ? t('auth.reset.sendCode')
        : t('auth.action.sendCode');

  useEffect(() => {
    const titleKey = adminMode
      ? 'auth.admin.title'
      : isReset
        ? 'auth.reset.title'
        : isRegister
          ? 'auth.register.title'
          : 'auth.login.title';
    document.title = t(titleKey);
  }, [adminMode, isRegister, isReset, t]);

  // 验证码重发倒计时：归零后按钮恢复可点。
  useEffect(() => {
    if (resendIn <= 0) {
      return;
    }
    const timer = window.setTimeout(() => setResendIn((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [resendIn]);

  // 仅当浏览器支持 WebAuthn 时才查询/展示 Passkey，避免在不支持的浏览器里
  // 多一次请求，也避免把不可用入口显示给用户。
  useEffect(() => {
    if (adminMode || isRegister || isReset || !isPasskeySupported()) {
      setPasskeyEnabled(false);
      return;
    }
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => {
        if (!cancelled) {
          setPasskeyEnabled(flags.passkey_enabled === true);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setPasskeyEnabled(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [adminMode, isRegister, isReset]);

  async function handlePasskeyLogin() {
    if (passkeyBusy || submitting) {
      return;
    }
    setError('');
    setPasskeyBusy(true);
    try {
      await loginWithPasskey();
      if (navigateBackAfterLogin()) {
        return;
      }
    } catch (caughtError) {
      setError(isPasskeyCancelled(caughtError) ? t('auth.passkey.cancelled') : t('auth.passkey.failed'));
    } finally {
      setPasskeyBusy(false);
    }
  }

  function focusFirstError(nextErrors: AuthFieldErrors) {
    const order: Array<[keyof AuthFieldErrors, string]> = [
      ['email', 'auth-email'],
      ['code', 'auth-email-code'],
      ['displayName', 'auth-display-name'],
      ['password', 'auth-password'],
      ['confirmPassword', 'auth-confirm-password'],
      ['terms', 'auth-terms'],
    ];
    for (const [key, elementId] of order) {
      if (nextErrors[key]) {
        const element = document.getElementById(elementId);
        element?.focus();
        return;
      }
    }
  }

  function validateLoginFields(): AuthFieldErrors {
    const next: AuthFieldErrors = {};
    if (!email.trim()) {
      next.email = t('auth.error.emailRequired');
    } else if (!isLikelyEmail(email)) {
      next.email = t('auth.error.emailInvalid');
    }
    if (isRegister) {
      if (emailVerificationCode.trim().length !== 6) {
        next.code = t('auth.error.codeFormat');
      }
      if (!displayName.trim()) {
        next.displayName = t('auth.error.requiredAll');
      }
    }
    if (!isEmailCodeLogin && !isRegister) {
      if (!password) {
        next.password = t('auth.error.passwordRequired');
      }
    }
    if (isRegister) {
      if (!password) {
        next.password = t('auth.error.passwordRequired');
      }
      if (!acceptedTerms) {
        next.terms = t('auth.register.termsRequired');
      }
    }
    return next;
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setFieldErrors({});

    if (isReset) {
      const next: AuthFieldErrors = {};
      if (!email.trim()) {
        next.email = t('auth.error.emailRequired');
      } else if (!isLikelyEmail(email)) {
        next.email = t('auth.error.emailInvalid');
      }
      if (!/^\d{6}$/.test(emailVerificationCode.trim())) {
        next.code = t('auth.error.codeFormat');
      }
      if (password.length < 8) {
        next.password = t('auth.reset.passwordTooShort');
      }
      if (confirmPassword !== password) {
        next.confirmPassword = t('auth.reset.mismatch');
      }
      if (Object.keys(next).length > 0) {
        setFieldErrors(next);
        focusFirstError(next);
        return;
      }
      setSubmitting(true);
      try {
        await resetPasswordWithEmailCode(email.trim(), emailVerificationCode.trim(), password);
        setResetSuccess(true);
        showToast({ message: t('auth.reset.success'), tone: 'success' });
      } catch (caughtError) {
        setError(translateError(caughtError, 'auth.reset.failed', 'auth'));
      } finally {
        setSubmitting(false);
      }
      return;
    }

    const nextErrors = validateLoginFields();
    if (Object.keys(nextErrors).length > 0) {
      setFieldErrors(nextErrors);
      focusFirstError(nextErrors);
      return;
    }

    setSubmitting(true);

    try {
      if (isRegister) {
        await register({
          email: email.trim(),
          emailVerificationCode: emailVerificationCode.trim(),
          displayName: displayName.trim(),
          password,
        });
      } else if (isEmailCodeLogin) {
        await loginWithEmailCode(email.trim(), emailVerificationCode.trim());
        if (navigateBackAfterLogin()) {
          return;
        }
      } else {
        await login({
          email: email.trim(),
          password,
        });
        if (navigateBackAfterLogin()) {
          return;
        }
      }
    } catch (caughtError) {
      if (isEmailCodeLogin && caughtError instanceof ApiError && caughtError.code === 'UNAUTHENTICATED') {
        setError(t('auth.error.codeInvalid'));
      } else {
        setError(translateError(caughtError, 'auth.error.requestFailed', 'auth'));
      }
    } finally {
      setSubmitting(false);
    }
  }

  function switchMode(nextMode: AuthMode) {
    setMode(nextMode);
    setLoginMethod('password');
    setError('');
    setFieldErrors({});
    setEmailCodeFeedback(null);
    setSendingEmailCode(false);
    setResendIn(0);
    setPassword('');
    setConfirmPassword('');
    setEmailVerificationCode('');
  }

  function switchLoginMethod(nextMethod: 'password' | 'email-code') {
    setLoginMethod(nextMethod);
    setError('');
    setFieldErrors({});
    setEmailCodeFeedback(null);
    setEmailVerificationCode('');
    setResendIn(0);
  }

  function handleEmailChange(event: ChangeEvent<HTMLInputElement>) {
    setEmail(event.target.value);
    setEmailVerificationCode('');
    setEmailCodeFeedback(null);
    setFieldErrors((current) => ({ ...current, email: undefined, code: undefined }));
    setResendIn(0);
  }

  function handleCodeChange(value: string) {
    setEmailVerificationCode(value.replace(/\D/g, '').slice(0, 6));
    setFieldErrors((current) => ({ ...current, code: undefined }));
  }

  async function handleSendRegistrationEmailCode() {
    setError('');
    setEmailCodeFeedback(null);
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      setEmailCodeFeedback({ kind: 'error', message: t('auth.error.emailRequiredForCode') });
      return;
    }
    if (!isLikelyEmail(trimmedEmail)) {
      setEmailCodeFeedback({ kind: 'error', message: t('auth.error.emailInvalid') });
      return;
    }

    setSendingEmailCode(true);
    try {
      const result = await requestRegistrationEmailCode(trimmedEmail);
      setEmailCodeFeedback({
        kind: 'success',
        message: t('auth.code.sentMasked', { email: maskEmail(result.email), minutes: result.expire_minutes }),
      });
      setResendIn(60);
    } catch (caughtError) {
      setEmailCodeFeedback({ kind: 'error', message: translateError(caughtError, 'auth.error.requestFailed', 'auth') });
    } finally {
      setSendingEmailCode(false);
    }
  }

  async function handleSendLoginEmailCode() {
    setError('');
    setEmailCodeFeedback(null);
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      setEmailCodeFeedback({ kind: 'error', message: t('auth.error.emailRequiredForCode') });
      return;
    }
    if (!isLikelyEmail(trimmedEmail)) {
      setEmailCodeFeedback({ kind: 'error', message: t('auth.error.emailInvalid') });
      return;
    }

    setSendingEmailCode(true);
    try {
      const result = await sendLoginEmailCode(trimmedEmail);
      setEmailCodeFeedback({
        kind: 'success',
        message: t(isReset ? 'auth.reset.codeSent' : 'auth.code.loginSentMasked', {
          email: maskEmail(result.email),
          minutes: result.expire_minutes,
        }),
      });
      setResendIn(60);
    } catch (caughtError) {
      setEmailCodeFeedback({ kind: 'error', message: translateError(caughtError, 'auth.error.codeSendFailed', 'auth') });
    } finally {
      setSendingEmailCode(false);
    }
  }

  const codeField = (id: string) => (
    <TextField
      id={id}
      label={isReset ? t('auth.reset.codeLabel') : t('auth.field.code')}
      value={emailVerificationCode}
      onChange={(event) => handleCodeChange(event.target.value)}
      autoComplete="one-time-code"
      inputMode="numeric"
      pattern="[0-9]*"
      maxLength={6}
      required
      error={fieldErrors.code}
      fieldClassName="auth-field"
    />
  );

  return (
    <main className="app-shell auth-app-shell" aria-label={t('auth.page.aria')}>
      <section className="phone-frame auth-frame auth-frame-form">
        <div className="auth-hero">
          <Avatar label={<ShieldCheck size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">
              {adminMode ? t('auth.admin.kicker') : isReset ? t('auth.reset.kicker') : t('auth.brand.kicker')}
            </p>
            <h1>
              {adminMode
                ? t('auth.admin.title')
                : isReset
                  ? t('auth.reset.title')
                  : isRegister
                    ? t('auth.register.title')
                    : t('auth.login.title')}
            </h1>
            {isReset ? (
              <p className="auth-hint">{t('auth.reset.description')}</p>
            ) : adminMode ? null : (
              <p className="auth-hint auth-hero-description">{t('auth.hero.description')}</p>
            )}
          </div>
        </div>

        <form className="auth-form" onSubmit={handleSubmit} noValidate>
          {!adminMode && mode === 'login' ? (
            <div className="auth-method-switch" role="group" aria-label={t('auth.method.aria')}>
              <Button
                type="button"
                variant={loginMethod === 'password' ? 'tonal' : 'text'}
                aria-pressed={loginMethod === 'password'}
                onClick={() => switchLoginMethod('password')}
              >
                {t('auth.method.password')}
              </Button>
              <Button
                type="button"
                variant={loginMethod === 'email-code' ? 'tonal' : 'text'}
                aria-pressed={loginMethod === 'email-code'}
                onClick={() => switchLoginMethod('email-code')}
              >
                {t('auth.method.emailCode')}
              </Button>
            </div>
          ) : null}

          {isReset ? (
            <>
              <TextField
                id="auth-email"
                label={t('auth.field.email')}
                value={email}
                onChange={handleEmailChange}
                type="email"
                autoComplete="email"
                required
                error={fieldErrors.email}
                fieldClassName="auth-field"
              />
              <Button
                className="auth-code-button"
                type="button"
                variant="tonal"
                onClick={handleSendLoginEmailCode}
                disabled={sendingEmailCode || resendIn > 0}
              >
                {codeButtonLabel}
              </Button>
              {emailCodeFeedback ? (
                <p
                  className={emailCodeFeedback.kind === 'error' ? 'auth-error' : 'auth-success'}
                  role={emailCodeFeedback.kind === 'error' ? 'alert' : 'status'}
                >
                  {emailCodeFeedback.message}
                </p>
              ) : null}
              {codeField('auth-email-code')}
              <PasswordField
                id="auth-password"
                label={t('auth.reset.newPassword')}
                value={password}
                onChange={(event) => {
                  setPassword(event.target.value);
                  setFieldErrors((current) => ({ ...current, password: undefined }));
                }}
                autoComplete="new-password"
                required
                error={fieldErrors.password}
                fieldClassName="auth-field"
              />
              <PasswordField
                id="auth-confirm-password"
                label={t('auth.reset.confirmPassword')}
                value={confirmPassword}
                onChange={(event) => {
                  setConfirmPassword(event.target.value);
                  setFieldErrors((current) => ({ ...current, confirmPassword: undefined }));
                }}
                autoComplete="new-password"
                required
                error={fieldErrors.confirmPassword}
                fieldClassName="auth-field"
              />
              <p className="auth-hint">{t('auth.reset.emailStepHint')}</p>
            </>
          ) : isRegister ? (
            <>
              <TextField
                id="auth-email"
                label={t('auth.field.email')}
                value={email}
                onChange={handleEmailChange}
                type="email"
                autoComplete="email"
                required
                error={fieldErrors.email}
                fieldClassName="auth-field"
              />

              <Button
                className="auth-code-button"
                type="button"
                variant="tonal"
                onClick={handleSendRegistrationEmailCode}
                disabled={sendingEmailCode || resendIn > 0}
              >
                {codeButtonLabel}
              </Button>

              {emailCodeFeedback ? (
                <p
                  className={emailCodeFeedback.kind === 'error' ? 'auth-error' : 'auth-success'}
                  role={emailCodeFeedback.kind === 'error' ? 'alert' : 'status'}
                >
                  {emailCodeFeedback.message}
                </p>
              ) : null}

              {codeField('auth-email-code')}
            </>
          ) : (
            <>
              <TextField
                id="auth-email"
                label={t('auth.field.email')}
                value={email}
                onChange={handleEmailChange}
                type="email"
                autoComplete="email"
                required
                error={fieldErrors.email}
                fieldClassName="auth-field"
              />

              {isEmailCodeLogin ? (
                <>
                  <Button
                    className="auth-code-button"
                    type="button"
                    variant="tonal"
                    onClick={handleSendLoginEmailCode}
                    disabled={sendingEmailCode || resendIn > 0}
                  >
                    {codeButtonLabel}
                  </Button>

                  {emailCodeFeedback ? (
                    <p
                      className={emailCodeFeedback.kind === 'error' ? 'auth-error' : 'auth-success'}
                      role={emailCodeFeedback.kind === 'error' ? 'alert' : 'status'}
                    >
                      {emailCodeFeedback.message}
                    </p>
                  ) : null}

                  {codeField('auth-email-code')}
                </>
              ) : null}
            </>
          )}

          {isRegister ? (
            <TextField
              id="auth-display-name"
              label={t('auth.field.displayName')}
              value={displayName}
              onChange={(event) => {
                setDisplayName(event.target.value);
                setFieldErrors((current) => ({ ...current, displayName: undefined }));
              }}
              autoComplete="nickname"
              required
              error={fieldErrors.displayName}
              fieldClassName="auth-field"
            />
          ) : null}

          {!isEmailCodeLogin && !isReset ? (
            <>
              <PasswordField
                id="auth-password"
                label={t('auth.field.password')}
                value={password}
                onChange={(event) => {
                  setPassword(event.target.value);
                  setFieldErrors((current) => ({ ...current, password: undefined }));
                }}
                autoComplete={isRegister ? 'new-password' : 'current-password'}
                required
                error={fieldErrors.password}
                fieldClassName="auth-field"
              />
              {!adminMode && !isRegister ? (
                <Button variant="text" className="auth-forgot" onClick={() => switchMode('reset')}>
                  {t('auth.login.forgotPassword')}
                </Button>
              ) : null}
            </>
          ) : null}

          {isRegister ? (
            <div className="auth-terms">
              <label className="auth-terms-label">
                <input
                  id="auth-terms"
                  type="checkbox"
                  checked={acceptedTerms}
                  aria-invalid={fieldErrors.terms ? true : undefined}
                  aria-describedby={fieldErrors.terms ? 'auth-terms-error' : undefined}
                  onChange={(event) => {
                    setAcceptedTerms(event.target.checked);
                    setFieldErrors((current) => ({ ...current, terms: undefined }));
                  }}
                />
                <span>
                  {t('auth.register.termsPrefix')}{' '}
                  <a href="https://agenticim.xyz/terms" target="_blank" rel="noreferrer">
                    {t('auth.register.termsLabel')}
                  </a>{' '}
                  {t('auth.register.and')}{' '}
                  <a href="https://agenticim.xyz/privacy" target="_blank" rel="noreferrer">
                    {t('auth.register.privacyLabel')}
                  </a>
                </span>
              </label>
              {fieldErrors.terms ? (
                <p id="auth-terms-error" className="form-error" role="alert">
                  {fieldErrors.terms}
                </p>
              ) : null}
            </div>
          ) : null}

          {prompt ? (
            <div className="auth-kicked" role="alert">
              <p>{prompt === KICKED_SESSION_MESSAGE ? t('auth.session.kicked') : prompt}</p>
              <p className="auth-hint">{t('auth.session.kickedNext')}</p>
              <Button variant="tonal" size="small" onClick={() => switchMode('reset')}>
                {t('auth.session.resetAction')}
              </Button>
            </div>
          ) : null}

          {resetSuccess ? (
            <p className="auth-success" role="status">
              {t('auth.reset.success')}
            </p>
          ) : null}

          {error ? (
            <p className="auth-error" role="alert">
              {error}
            </p>
          ) : null}

          <Button className="auth-submit" type="submit" loading={submitting} disabled={isSubmitDisabled || passkeyBusy}>
            {submitting
              ? isReset
                ? t('auth.reset.submitting')
                : t('auth.action.pleaseWait')
              : isReset
                ? t('auth.reset.submit')
                : isRegister
                  ? t('auth.action.register')
                  : t('auth.action.login')}
          </Button>

          {isReset ? (
            <Button variant="text" onClick={() => switchMode('login')}>
              {t('auth.reset.backToLogin')}
            </Button>
          ) : null}
        </form>

        {!adminMode && !isRegister && !isReset && passkeyEnabled ? (
          <div className="auth-passkey">
            <span className="auth-oauth-label">{t('auth.passkey.or')}</span>
            <Button
              type="button"
              variant="tonal"
              className="auth-passkey-button"
              onClick={handlePasskeyLogin}
              disabled={passkeyBusy || submitting}
            >
              {passkeyBusy ? t('auth.action.pleaseWait') : t('auth.passkey.login')}
            </Button>
          </div>
        ) : null}

        {!adminMode ? (
          <div className="auth-oauth">
            <span className="auth-oauth-label">{t('auth.oauth.other')}</span>
            <OAuthButton href="/auth/google/start" label={t('auth.oauth.google')} provider="google" />
            <OAuthButton href="/auth/github/start" label={t('auth.oauth.github')} provider="github" />
          </div>
        ) : null}

        {!adminMode ? (
          <div className="auth-switch">
            {isRegister || isReset ? (
              <Button variant="text" onClick={() => switchMode('login')}>
                {t('auth.switch.toLogin')}
              </Button>
            ) : (
              <Button variant="text" onClick={() => switchMode('register')}>
                {t('auth.switch.toRegister')}
              </Button>
            )}
          </div>
        ) : null}
      </section>
    </main>
  );
}

function isLikelyEmail(value: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value.trim());
}

// ── Page rendering ─────────────────────────────────────────────────────────

type RenderPageArgs = {
  t: TFunction;
  tab: TabKey;
  currentUser: UserProfile;
  updateProfile: (patch: UserProfilePatch) => Promise<void>;
  handleLogout: () => void;
  requestLogoutConfirm: () => void;
  userApi: UserApi;
  contactsApi: ContactsApi;
  groupsApi: GroupsApi;
  messageApi: MessageApi;
  mediaApi: MediaApi;
  uploadAvatar: (file: File) => Promise<UserProfile>;
  feedbackApi: ReturnType<typeof createFeedbackApi>;
  creditApi: ReturnType<typeof createCreditApi>;
  creditTopUp: ReturnType<typeof useCreditTopUp>;
  webSocketUrl: string | undefined;
  activeWebSocketToken: string | undefined;
  webSocketFactory: WebSocketFactory | undefined;
  handleWebSocketAuthFailure: (failure: unknown) => void;
  startChatSignal: number;
  pendingChatProfile: UserProfile | null;
  pendingGroup: Group | null;
  clearPendingChatProfile: () => void;
  clearPendingGroup: () => void;
  openChatFromContact: (profile: UserProfile) => void;
  openGroupFromContact: (group: Group) => void;
  organizationsApi: ReturnType<typeof createOrganizationsApi>;
  organizationContext: OrganizationContext | null;
  selectOrganization: (context: OrganizationContext | null) => void;
  pendingConversationId: string | null;
  clearPendingConversation: () => void;
  handleConversationChange: (conversationId: string | null) => void;
  momentsApi: MomentsApi;
  conversationId: string | null;
  onConversationSelect: (conversationId: string | null) => void;
  onOpenMoments: () => void;
  workspaceSwitcher: ReactNode;
};

function renderPage(args: RenderPageArgs) {
  const { tab } = args;
  if (tab === 'messages') {
    return (
      <MessagesPage
        currentUserId={args.currentUser.user_id}
        userApi={args.userApi}
        messageApi={args.messageApi}
        mediaApi={args.mediaApi}
        contactsApi={args.contactsApi}
        groupsApi={args.groupsApi}
        webSocketUrl={args.webSocketUrl}
        webSocketToken={args.activeWebSocketToken}
        webSocketFactory={args.webSocketFactory}
        onAuthFailure={args.handleWebSocketAuthFailure}
        startChatSignal={args.startChatSignal}
        pendingChatProfile={args.pendingChatProfile}
        pendingGroup={args.pendingGroup}
        onPendingChatConsumed={args.clearPendingChatProfile}
        onPendingGroupConsumed={args.clearPendingGroup}
        pendingConversationId={args.pendingConversationId}
        onPendingConversationConsumed={args.clearPendingConversation}
        onConversationChange={args.handleConversationChange}
        conversationId={args.conversationId}
        onConversationSelect={args.onConversationSelect}
        onOpenMoments={args.onOpenMoments}
        workspaceSwitcher={args.workspaceSwitcher}
      />
    );
  }

  if (tab === 'contacts') {
    return (
      <ContactsPage
        userApi={args.userApi}
        contactsApi={args.contactsApi}
        groupsApi={args.groupsApi}
        orgId={args.organizationContext?.id}
        orgName={args.organizationContext?.name}
        onStartChat={args.openChatFromContact}
        onOpenGroup={args.openGroupFromContact}
      />
    );
  }

  return (
    <MePage
      profile={args.currentUser}
      onUpdateProfile={args.updateProfile}
      onUploadAvatar={args.uploadAvatar}
      onOpenFeedback={() => navigateTo('/feedback')}
      onOpenCredit={() => navigateTo('/me/credit')}
      onOpenPasswordReset={() => {
        window.sessionStorage.setItem('agents-im.auth.reset-requested', '1');
        args.handleLogout();
      }}
      creditApi={args.creditApi}
      onTopUp={args.creditTopUp.topUp}
      topUpBusy={args.creditTopUp.busy}
      topUpError={args.creditTopUp.error}
      onLogout={args.requestLogoutConfirm}
      contactsApi={args.contactsApi}
      onOpenContacts={() => navigateTo('/contacts')}
    />
  );
}

// ── helpers ────────────────────────────────────────────────────────────────

function isAgentRoute() {
  return window.location.pathname === '/agent' || window.location.pathname.startsWith('/agent/');
}

function normalizePath(pathname: string): string {
  return pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
}

function isGoogleCompleteRoute() {
  return normalizePath(window.location.pathname) === '/auth/google/complete';
}

function isGitHubCompleteRoute() {
  return normalizePath(window.location.pathname) === '/auth/github/complete';
}

function isAdminRoute() {
  const { hostname, pathname } = window.location;
  const adminHosts = new Set(['ms.agenticim.xyz', 'ms.agtim.xyz', 'admin.agtim.xyz']);
  return adminHosts.has(hostname) || pathname === '/admin' || pathname.startsWith('/admin/');
}

function readOrganizationContext(): OrganizationContext | null {
  try {
    const raw = window.localStorage.getItem('agents-im.org-context');
    if (!raw) {
      return null;
    }
    const parsed = JSON.parse(raw) as Partial<OrganizationContext>;
    if (typeof parsed.id === 'string' && parsed.id.trim() && typeof parsed.name === 'string') {
      return { id: parsed.id, name: parsed.name };
    }
  } catch {
    // ignore malformed persisted context
  }
  return null;
}

function persistOrganizationContext(context: OrganizationContext | null) {
  try {
    if (context) {
      window.localStorage.setItem('agents-im.org-context', JSON.stringify(context));
    } else {
      window.localStorage.removeItem('agents-im.org-context');
    }
  } catch {
    // localStorage may be unavailable; the in-memory context still works.
  }
}

function userProfileFromAuth(user: AuthUser): UserProfile {
  return {
    user_id: user.userId,
    email: user.email,
    display_name: user.displayName,
    name: user.name ?? user.displayName,
    gender: user.gender ?? '',
    birth_date: user.birth_date ?? '',
    region: user.region ?? '',
    account_type: user.accountType,
    avatar_media_id: user.avatarMediaId,
    avatar_url: user.avatarUrl,
  };
}

function authUserFromProfile(profile: UserProfile): AuthUser {
  return {
    userId: profile.user_id,
    email: profile.email,
    displayName: profile.display_name || profile.name || emailHandle(profile.email),
    name: profile.name,
    gender: profile.gender,
    birth_date: profile.birth_date,
    region: profile.region,
    accountType: profile.account_type,
    avatarMediaId: profile.avatar_media_id,
    avatarUrl: profile.avatar_url,
  };
}

export default App;
