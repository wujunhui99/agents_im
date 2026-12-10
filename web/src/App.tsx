import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import { Building2, Compass, Contact, MessageCircle, ShieldCheck, UserRound } from 'lucide-react';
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
import ContactsPage, { friendshipToUserProfile, isAcceptedFriendship } from './components/ContactsPage';
import { Avatar } from './components/ui/Avatar';
import { Button } from './components/ui/Button';
import { TabBar, type TabDefinition } from './components/ui/TabBar';
import { TopBar } from './components/ui/TopBar';
import { TextField } from './components/ui/TextField';
import { MessagesPage } from './features/messages/MessagesPage';
import { OAuthButton } from './components/OAuthButtons';
import { DiscoverPage } from './pages/DiscoverPage';
import { AdminConsole } from './pages/AdminConsole';
import { AgentAuthPage } from './pages/AgentAuthPage';
import { FeedbackPage } from './pages/FeedbackPage';
import { CreditLedgerPage } from './pages/CreditLedgerPage';
import { useCreditTopUp } from './features/credit/useCreditTopUp';
import type { CreditTopUpSelection } from './features/credit/creditPlans';
import { GitHubCompletePage } from './pages/GitHubCompletePage';
import { GoogleCompletePage } from './pages/GoogleCompletePage';
import { MePage } from './pages/MePage';
import { MomentsPage } from './pages/MomentsPage';
import { OrganizationsPage, type OrganizationContext } from './pages/OrganizationsPage';
import { useI18n, type TFunction } from './i18n';
import { uploadAvatarForProfile } from './utils/avatarUpload';
import { isPasskeyCancelled, isPasskeySupported } from './utils/passkey';
import { emailHandle } from './utils/profileDisplay';
import {
  buildSendMessageRequest,
  contactMatchesQuery,
  installWebMcp,
  type WebMcpAppState,
  type WebMcpContact,
  type WebMcpTab,
} from './webmcp';

type TabKey = 'messages' | 'contacts' | 'organizations' | 'discover' | 'me';
type AppRoute = 'main' | 'feedback' | 'credit' | 'moments';

const CREDIT_LEDGER_PATH = '/me/credit';
const MOMENTS_PATH = '/discover/moments';

type AppProps = {
  initialUser?: UserProfile;
  userApi?: UserApi;
  webSocketUrl?: string;
  webSocketToken?: string;
  webSocketFactory?: WebSocketFactory;
};

function App(props: AppProps) {
  return (
    <AuthProvider>
      <AuthGate {...props} />
    </AuthProvider>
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
    return <AdminConsole adminApi={adminApi} mediaApi={adminMediaApi} adminEmail={session.user.email} />;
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
  const tabs: TabDefinition<TabKey>[] = useMemo(
    () => [
      { key: 'messages', label: t('nav.messages'), icon: MessageCircle },
      { key: 'contacts', label: t('nav.contacts'), icon: Contact },
      { key: 'organizations', label: t('nav.organizations'), icon: Building2 },
      { key: 'discover', label: t('nav.discover'), icon: Compass },
      { key: 'me', label: t('nav.me'), icon: UserRound },
    ],
    [t],
  );
  const [activeTab, setActiveTab] = useState<TabKey>('messages');
  const [mountedTabs, setMountedTabs] = useState<Set<TabKey>>(() => new Set(['messages']));
  const [appRoute, setAppRoute] = useState<AppRoute>(() => appRouteFromLocation());
  const [currentUser, setCurrentUser] = useState<UserProfile>(() => initialUser ?? userProfileFromAuth(authUser));
  const [startChatSignal] = useState(0);
  const [pendingChatProfile, setPendingChatProfile] = useState<UserProfile | null>(null);
  const [pendingGroup, setPendingGroup] = useState<Group | null>(null);
  const [organizationContext, setOrganizationContext] = useState<OrganizationContext | null>(() => readOrganizationContext());
  const [pendingConversationId, setPendingConversationId] = useState<string | null>(null);
  // Latest state for WebMCP tools. Tools read this ref instead of closing over
  // React state, so navigating never re-registers tools or loses the binding.
  const webMcpStateRef = useRef<WebMcpAppState>({
    tab: 'messages',
    user_id: currentUser.user_id,
    conversation_id: null,
  });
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
  // Payment entry: Pancake hosted checkout in the same tab (existing flow).
  // A future embedded provider (Waffo Pay / Stripe) only needs to replace the
  // controller's launch function; the Credit card itself has no payment logic.
  const creditTopUp = useCreditTopUp({ profile: currentUser });
  const adminApi = useMemo(() => createAdminApi(authedApiClient), [authedApiClient]);
  const activeWebSocketToken = webSocketToken ?? session?.token;
  const handleWebSocketAuthFailure = useCallback(() => {
    handleAuthFailure({ token: activeWebSocketToken ?? null });
  }, [activeWebSocketToken, handleAuthFailure]);

  const switchTab = useCallback((nextTab: TabKey) => {
    setActiveTab(nextTab);
    setMountedTabs((current) => {
      if (current.has(nextTab)) {
        return current;
      }
      return new Set(current).add(nextTab);
    });
  }, []);

  // 浏览器标题随 tab 与语言变化，便于多标签页/自动化区分当前页面。
  useEffect(() => {
    const label =
      appRoute === 'feedback'
        ? t('me.feedback.title')
        : appRoute === 'credit'
          ? t('me.credit.title')
          : appRoute === 'moments'
            ? t('moments.title')
            : t(`nav.${activeTab}`);
    document.title = `${label} · ${t('common.app.name')}`;
  }, [activeTab, appRoute, t]);

  const handleConversationChange = useCallback((conversationId: string | null) => {
    webMcpStateRef.current = { ...webMcpStateRef.current, conversation_id: conversationId };
  }, []);

  const clearPendingConversation = useCallback(() => {
    setPendingConversationId(null);
  }, []);

  // WebMCP 只在显式开关（env / ?webmcp=test / localStorage）命中时注册；
  // 生产构建默认 no-op。context 全部通过参数注入，本模块不持有全局状态。
  useEffect(() => {
    // Admin console has an elevated session and exposes no WebMCP tools; do not
    // register the end-user tools there even if a test switch is present.
    if (isAdminRoute()) {
      return undefined;
    }
    const installation = installWebMcp({
      context: {
        getState: () => ({
          tab: webMcpStateRef.current.tab,
          user_id: webMcpStateRef.current.user_id,
          conversation_id: webMcpStateRef.current.conversation_id,
        }),
        switchTab: (tab: WebMcpTab) => {
          webMcpStateRef.current = { ...webMcpStateRef.current, tab };
          switchTab(tab);
        },
        openConversation: (conversationId: string) => {
          webMcpStateRef.current = { ...webMcpStateRef.current, conversation_id: conversationId };
          setPendingConversationId(conversationId);
          switchTab('messages');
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
  }, [contactsApi, messageApi, switchTab]);

  useEffect(() => {
    function handlePopState() {
      setAppRoute(appRouteFromLocation());
    }

    window.addEventListener('popstate', handlePopState);
    return () => window.removeEventListener('popstate', handlePopState);
  }, []);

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
    switchTab('messages');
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
    switchTab('messages');
  }

  function clearPendingChatProfile() {
    setPendingChatProfile((current) => {
      if (!current) {
        return current;
      }
      window.setTimeout(() => setPendingChatProfile(null), 0);
      return current;
    });
  }

  function clearPendingGroup() {
    setPendingGroup((current) => {
      if (!current) {
        return current;
      }
      window.setTimeout(() => setPendingGroup(null), 0);
      return current;
    });
  }

  function openFeedbackPage() {
    if (window.location.pathname !== '/feedback') {
      window.history.pushState({ route: 'feedback' }, '', '/feedback');
    }
    setAppRoute('feedback');
  }

  function closeFeedbackPage() {
    if (window.location.pathname === '/feedback' && window.history.length > 1) {
      window.history.back();
      return;
    }
    window.history.replaceState({}, '', '/');
    setAppRoute('main');
  }

  function openCreditLedgerPage() {
    if (window.location.pathname !== CREDIT_LEDGER_PATH) {
      window.history.pushState({ route: 'credit' }, '', CREDIT_LEDGER_PATH);
    }
    setAppRoute('credit');
  }

  function closeCreditLedgerPage() {
    if (window.location.pathname === CREDIT_LEDGER_PATH && window.history.length > 1) {
      window.history.back();
      return;
    }
    window.history.replaceState({}, '', '/');
    setAppRoute('main');
  }

  function openMomentsPage() {
    if (window.location.pathname !== MOMENTS_PATH) {
      window.history.pushState({ route: 'moments' }, '', MOMENTS_PATH);
    }
    setAppRoute('moments');
  }

  function closeMomentsPage() {
    if (window.location.pathname === MOMENTS_PATH && window.history.length > 1) {
      window.history.back();
      return;
    }
    window.history.replaceState({}, '', '/');
    setAppRoute('main');
  }

  if (isAdminRoute()) {
    return <AdminConsole adminApi={adminApi} adminEmail={session?.user.email} />;
  }

  if (appRoute === 'moments') {
    return (
      <main className="app-shell" aria-label={t('common.app.frameAria')}>
        <section className="phone-frame">
          <TopBar title={t('moments.title')} onBack={closeMomentsPage} />
          <section className="content-area">
            <MomentsPage currentUser={currentUser} momentsApi={momentsApi} mediaApi={mediaApi} />
          </section>
        </section>
      </main>
    );
  }

  if (appRoute === 'feedback') {
    return (
      <main className="app-shell" aria-label={t('common.app.frameAria')}>
        <section className="phone-frame">
          <TopBar title={t('me.feedback.title')} onBack={closeFeedbackPage} />
          <section className="content-area">
            <FeedbackPage
              mediaApi={mediaApi}
              onSubmitFeedback={(request: SubmitFeedbackRequest) => feedbackApi.submitFeedback(request).then(() => undefined)}
            />
          </section>
        </section>
      </main>
    );
  }

  if (appRoute === 'credit') {
    return (
      <main className="app-shell" aria-label={t('common.app.frameAria')}>
        <section className="phone-frame">
          <TopBar title={t('me.credit.title')} onBack={closeCreditLedgerPage} />
          <section className="content-area">
            <CreditLedgerPage profile={currentUser} creditApi={creditApi} />
          </section>
        </section>
      </main>
    );
  }

  return (
    <main className="app-shell" aria-label={t('common.app.frameAria')}>
      <section className="phone-frame">
        <section className="content-area">
          {tabs.map((tab) => {
            const isActive = tab.key === activeTab;
            if (!isActive && !mountedTabs.has(tab.key)) {
              return null;
            }

            return (
              <section
                className={`tab-panel ${isActive ? 'tab-panel-active' : 'tab-panel-inactive'}`}
                data-active={isActive ? 'true' : 'false'}
                role="tabpanel"
                aria-label={tab.label}
                aria-hidden={isActive ? undefined : true}
                inert={isActive ? undefined : true}
                hidden={!isActive}
                key={tab.key}
              >
                {renderPage(
                  t,
                  tab.key,
                  currentUser,
                  updateProfile,
                  handleLogout,
                  effectiveUserApi,
                  contactsApi,
                  groupsApi,
                  messageApi,
                  mediaApi,
                  uploadAvatar,
                  openFeedbackPage,
                  openCreditLedgerPage,
                  creditApi,
                  creditTopUp.topUp,
                  creditTopUp.busy,
                  creditTopUp.error,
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
                  openMomentsPage,
                )}
              </section>
            );
          })}
        </section>

        <TabBar tabs={tabs} activeTab={activeTab} onChange={switchTab} />
      </section>
    </main>
  );
}

function isAgentRoute() {
  return window.location.pathname === '/agent' || window.location.pathname.startsWith('/agent/');
}

function normalizePath(pathname: string): string {
  // The ingress routes /auth/google/complete and /auth/github/complete by prefix
  // to the web SPA, so a trailing slash can reach this bundle. Match it as the
  // completion route instead of falling back to the login page.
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

function appRouteFromLocation(): AppRoute {
  if (window.location.pathname === '/feedback') {
    return 'feedback';
  }
  if (window.location.pathname === MOMENTS_PATH) {
    return 'moments';
  }
  if (window.location.pathname === CREDIT_LEDGER_PATH) {
    return 'credit';
  }
  return 'main';
}

export function AuthPage({ prompt = '', adminMode = false }: { prompt?: string; adminMode?: boolean }) {
  const { t, translateError } = useI18n();
  const { login, register, requestRegistrationEmailCode, sendLoginEmailCode, loginWithEmailCode, loginWithPasskey } = useAuth();
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [loginMethod, setLoginMethod] = useState<'password' | 'email-code'>('password');
  const [email, setEmail] = useState('');
  const [emailVerificationCode, setEmailVerificationCode] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [emailCodeFeedback, setEmailCodeFeedback] = useState<{ kind: 'error' | 'success'; message: string } | null>(null);
  const [sendingEmailCode, setSendingEmailCode] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [resendIn, setResendIn] = useState(0);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [passkeyEnabled, setPasskeyEnabled] = useState(false);
  const isRegister = !adminMode && mode === 'register';
  const isEmailCodeLogin = !adminMode && mode === 'login' && loginMethod === 'email-code';
  const canSubmitRegister =
    email.trim() !== '' &&
    emailVerificationCode.trim() !== '' &&
    displayName.trim() !== '' &&
    password !== '';
  const canSubmitEmailCodeLogin = email.trim() !== '' && /^\d{6}$/.test(emailVerificationCode.trim());
  const isSubmitDisabled =
    submitting || (isRegister && !canSubmitRegister) || (isEmailCodeLogin && !canSubmitEmailCodeLogin);
  const codeButtonLabel = sendingEmailCode
    ? t('auth.action.sending')
    : resendIn > 0
      ? t('auth.action.resendIn', { seconds: resendIn })
      : t('auth.action.sendCode');

  useEffect(() => {
    const titleKey = adminMode ? 'auth.admin.title' : isRegister ? 'auth.register.title' : 'auth.login.title';
    document.title = t(titleKey);
  }, [adminMode, isRegister, t]);

  // 登录验证码重发倒计时：归零后按钮恢复可点。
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
    if (adminMode || isRegister || !isPasskeySupported()) {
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
  }, [adminMode, isRegister]);

  async function handlePasskeyLogin() {
    if (passkeyBusy || submitting) {
      return;
    }
    setError('');
    setPasskeyBusy(true);
    try {
      await loginWithPasskey();
      // 与密码登录一致：从 /oauth/authorize 发起的登录回到 consent 页。
      if (navigateBackAfterLogin()) {
        return;
      }
    } catch (caughtError) {
      // 取消/超时与真实失败分开提示；邮箱+密码表单始终保留，不自动提交。
      // 不展示后端验签细节；失败统一提示并保留邮箱/密码 fallback。
      setError(isPasskeyCancelled(caughtError) ? t('auth.passkey.cancelled') : t('auth.passkey.failed'));
    } finally {
      setPasskeyBusy(false);
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');

    if (isRegister && !canSubmitRegister) {
      setError(t('auth.error.requiredAll'));
      return;
    }
    if (!email.trim()) {
      setError(t('auth.error.emailRequired'));
      return;
    }
    if (isEmailCodeLogin) {
      if (!isLikelyEmail(email)) {
        setError(t('auth.error.emailInvalid'));
        return;
      }
      if (!/^\d{6}$/.test(emailVerificationCode.trim())) {
        setError(t('auth.error.codeFormat'));
        return;
      }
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
        // A login started from /oauth/authorize returns to the consent page.
        if (navigateBackAfterLogin()) {
          return;
        }
      } else {
        await login({
          email: email.trim(),
          password,
        });
        // A login started from /oauth/authorize returns to the consent page.
        // return_to is validated against the current origin and the fixed
        // /oauth/authorize path, so this cannot become an open redirect.
        if (navigateBackAfterLogin()) {
          return;
        }
      }
    } catch (caughtError) {
      if (isEmailCodeLogin && caughtError instanceof ApiError && caughtError.code === 'UNAUTHENTICATED') {
        // 账号不存在与验证码错误/过期统一提示，不泄露账号是否存在。
        setError(t('auth.error.codeInvalid'));
      } else {
        setError(translateError(caughtError, 'auth.error.requestFailed', 'auth'));
      }
    } finally {
      setSubmitting(false);
    }
  }

  function switchMode(nextMode: 'login' | 'register') {
    setMode(nextMode);
    setLoginMethod('password');
    setError('');
    setEmailCodeFeedback(null);
    setSendingEmailCode(false);
    setResendIn(0);
  }

  function switchLoginMethod(nextMethod: 'password' | 'email-code') {
    setLoginMethod(nextMethod);
    setError('');
    setEmailCodeFeedback(null);
    setEmailVerificationCode('');
    setResendIn(0);
  }

  function handleEmailChange(event: ChangeEvent<HTMLInputElement>) {
    setEmail(event.target.value);
    setEmailVerificationCode('');
    setEmailCodeFeedback(null);
    setResendIn(0);
  }

  async function handleSendRegistrationEmailCode() {
    setError('');
    setEmailCodeFeedback(null);
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      setEmailCodeFeedback({ kind: 'error', message: t('auth.error.emailRequiredForCode') });
      return;
    }

    setSendingEmailCode(true);
    try {
      const result = await requestRegistrationEmailCode(trimmedEmail);
      setEmailCodeFeedback({
        kind: 'success',
        message: t('auth.code.sent', { email: result.email, minutes: result.expire_minutes }),
      });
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
        message: t('auth.code.loginSent', { email: result.email, minutes: result.expire_minutes }),
      });
      setResendIn(60);
    } catch (caughtError) {
      setEmailCodeFeedback({ kind: 'error', message: translateError(caughtError, 'auth.error.requestFailed', 'auth') });
    } finally {
      setSendingEmailCode(false);
    }
  }

  return (
    <main className="app-shell auth-app-shell" aria-label={t('auth.page.aria')}>
      <section className="phone-frame auth-frame">
        <div className="auth-hero">
          <Avatar label={<ShieldCheck size={30} />} color="green" size="large" />
          <div className="auth-hero-copy">
            <p className="auth-kicker">{adminMode ? t('auth.admin.kicker') : t('auth.brand.kicker')}</p>
            <h1>{adminMode ? t('auth.admin.title') : isRegister ? t('auth.register.title') : t('auth.login.title')}</h1>
          </div>
        </div>

        <form className="auth-form" onSubmit={handleSubmit}>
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

          {isRegister ? (
            <>
              <TextField
                id="auth-email"
                label={t('auth.field.email')}
                value={email}
                onChange={handleEmailChange}
                type="email"
                autoComplete="email"
                required
                fieldClassName="auth-field"
              />

              <Button
                className="auth-code-button"
                type="button"
                variant="tonal"
                onClick={handleSendRegistrationEmailCode}
                disabled={sendingEmailCode}
              >
                {sendingEmailCode ? t('auth.action.sending') : t('auth.action.sendCode')}
              </Button>

              {emailCodeFeedback ? (
                <p
                  className={emailCodeFeedback.kind === 'error' ? 'auth-error' : 'auth-success'}
                  role={emailCodeFeedback.kind === 'error' ? 'alert' : 'status'}
                >
                  {emailCodeFeedback.message}
                </p>
              ) : null}

              <TextField
                id="auth-email-code"
                label={t('auth.field.code')}
                value={emailVerificationCode}
                onChange={(event) => setEmailVerificationCode(event.target.value)}
                autoComplete="one-time-code"
                inputMode="numeric"
                required
                fieldClassName="auth-field"
              />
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

                  <TextField
                    id="auth-email-code"
                    label={t('auth.field.code')}
                    value={emailVerificationCode}
                    onChange={(event) => setEmailVerificationCode(event.target.value)}
                    autoComplete="one-time-code"
                    inputMode="numeric"
                    required
                    fieldClassName="auth-field"
                  />
                </>
              ) : null}
            </>
          )}

          {isRegister ? (
            <TextField
              id="auth-display-name"
              label={t('auth.field.displayName')}
              value={displayName}
              onChange={(event) => setDisplayName(event.target.value)}
              autoComplete="nickname"
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {!isEmailCodeLogin ? (
            <TextField
              id="auth-password"
              label={t('auth.field.password')}
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              type="password"
              autoComplete={isRegister ? 'new-password' : 'current-password'}
              required
              fieldClassName="auth-field"
            />
          ) : null}

          {prompt ? (
            <p className="auth-error" role="alert">
              {prompt === KICKED_SESSION_MESSAGE ? t('auth.session.kicked') : prompt}
            </p>
          ) : null}

          {error ? (
            <p className="auth-error" role="alert">
              {error}
            </p>
          ) : null}

          <Button className="auth-submit" type="submit" disabled={isSubmitDisabled || passkeyBusy}>
            {submitting ? t('auth.action.pleaseWait') : isRegister ? t('auth.action.register') : t('auth.action.login')}
          </Button>
        </form>

        {!adminMode && !isRegister && passkeyEnabled ? (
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
            {isRegister ? (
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

function renderPage(
  t: TFunction,
  tab: TabKey,
  currentUser: UserProfile,
  onUpdateProfile: (patch: UserProfilePatch) => Promise<void>,
  onLogout: () => void,
  userApi: UserApi,
  contactsApi: ContactsApi,
  groupsApi: GroupsApi,
  messageApi: MessageApi,
  mediaApi: MediaApi,
  onUploadAvatar: (file: File) => Promise<UserProfile>,
  onOpenFeedback: () => void,
  onOpenCredit: () => void,
  creditApi: ReturnType<typeof createCreditApi>,
  onTopUp: (selection: CreditTopUpSelection) => void,
  topUpBusy: boolean,
  topUpError: string,
  webSocketUrl: string | undefined,
  webSocketToken: string | undefined,
  webSocketFactory: WebSocketFactory | undefined,
  onAuthFailure: (failure: unknown) => void,
  startChatSignal: number,
  pendingChatProfile: UserProfile | null,
  pendingGroup: Group | null,
  onPendingChatConsumed: () => void,
  onPendingGroupConsumed: () => void,
  onOpenChatFromContact: (profile: UserProfile) => void,
  onOpenGroupFromContact: (group: Group) => void,
  organizationsApi: ReturnType<typeof createOrganizationsApi>,
  organizationContext: OrganizationContext | null,
  onSelectOrganization: (context: OrganizationContext | null) => void,
  pendingConversationId: string | null,
  onPendingConversationConsumed: () => void,
  onConversationChange: (conversationId: string | null) => void,
  momentsApi: MomentsApi,
  onOpenMoments: () => void,
) {
  if (tab === 'messages') {
    return (
      <MessagesPage
        currentUserId={currentUser.user_id}
        userApi={userApi}
        messageApi={messageApi}
        mediaApi={mediaApi}
        contactsApi={contactsApi}
        groupsApi={groupsApi}
        webSocketUrl={webSocketUrl}
        webSocketToken={webSocketToken}
        webSocketFactory={webSocketFactory}
        onAuthFailure={onAuthFailure}
        startChatSignal={startChatSignal}
        pendingChatProfile={pendingChatProfile}
        pendingGroup={pendingGroup}
        onPendingChatConsumed={onPendingChatConsumed}
        onPendingGroupConsumed={onPendingGroupConsumed}
        pendingConversationId={pendingConversationId}
        onPendingConversationConsumed={onPendingConversationConsumed}
        onConversationChange={onConversationChange}
      />
    );
  }

  if (tab === 'contacts') {
    return (
      <ContactsPage
        userApi={userApi}
        contactsApi={contactsApi}
        groupsApi={groupsApi}
        orgId={organizationContext?.id}
        orgName={organizationContext?.name}
        onStartChat={onOpenChatFromContact}
        onOpenGroup={onOpenGroupFromContact}
      />
    );
  }

  if (tab === 'organizations') {
    return (
      <OrganizationsPage
        api={organizationsApi}
        context={organizationContext}
        onSelectOrganization={onSelectOrganization}
      />
    );
  }

  if (tab === 'discover') {
    return <DiscoverPage onOpenMoments={onOpenMoments} />;
  }

  return (
    <MePage
      profile={currentUser}
      onUpdateProfile={onUpdateProfile}
      onUploadAvatar={onUploadAvatar}
      onOpenFeedback={onOpenFeedback}
      onOpenCredit={onOpenCredit}
      creditApi={creditApi}
      onTopUp={onTopUp}
      topUpBusy={topUpBusy}
      topUpError={topUpError}
      onLogout={onLogout}
    />
  );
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
