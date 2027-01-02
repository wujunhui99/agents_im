import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  createAuthApi,
  type AuthResponse,
  type LoginEmailCodeData,
  type RegistrationEmailCodeData,
  type SocialExchangeRequest,
} from '../api/auth';
import { createPasskeyApi } from '../api/passkey';
import {
  createAgentAuthApi,
  type AgentEmailCodeData,
  type AgentRegisterRequest,
  type AgentRegisterResponse,
  type AgentResetPasswordData,
  type AgentVerifyEmailResponse,
} from '../api/agentAuth';
import { ApiError, createApiClient } from '../api/client';
import { clearStoredSession, readStoredSession, writeStoredSession, type AuthSession, type AuthUser } from './session';
import { emailHandle } from '../utils/profileDisplay';
import { runPasskeyLogin } from '../utils/passkey';
import { hasSsoHint } from './sso';
import { clearSignupAttribution } from '../utils/signupAttribution';

type RegisterInput = {
  email: string;
  emailVerificationCode: string;
  displayName: string;
};

type AgentLoginInput = {
  email: string;
  password: string;
};

type AuthContextValue = {
  session: AuthSession | null;
  authPrompt: string;
  register(input: RegisterInput): Promise<AuthSession>;
  requestRegistrationEmailCode(email: string): Promise<RegistrationEmailCodeData>;
  sendLoginEmailCode(email: string): Promise<LoginEmailCodeData>;
  loginWithEmailCode(email: string, code: string): Promise<AuthSession>;
  startGoogleLogin(): Promise<void>;
  startGitHubLogin(): Promise<void>;
  completeGoogleLogin(input: SocialExchangeRequest): Promise<OAuthLoginResult>;
  completeGitHubLogin(input: SocialExchangeRequest): Promise<OAuthLoginResult>;
  /** Env-gated reviewer test-account password login (issue #796). */
  loginReviewer(email: string, password: string): Promise<AuthSession>;
  /** Passkey/WebAuthn 登录；失败时保留邮箱验证码登录路径。 */
  loginWithPasskey(): Promise<AuthSession>;
  loginAgent(input: AgentLoginInput): Promise<AuthSession>;
  registerAgent(input: AgentRegisterRequest): Promise<AgentRegisterResponse>;
  verifyAgentEmail(email: string, code: string): Promise<AgentVerifyEmailResponse>;
  resendAgentVerification(email: string): Promise<AgentEmailCodeData>;
  requestAgentPasswordReset(email: string): Promise<AgentEmailCodeData>;
  resetAgentPassword(email: string, code: string, password: string): Promise<AgentResetPasswordData>;
  updateSessionUser(input: Partial<AuthUser>): void;
  syncSharedSessionFromToken(token: string): Promise<AuthResponse>;
  logout(): void;
  handleAuthFailure(input?: AuthFailureInput): void;
};

export type OAuthLoginResult = {
  session: AuthSession;
  returnOrigin?: string;
};

const AuthContext = createContext<AuthContextValue | null>(null);
export const KICKED_SESSION_MESSAGE = '账号已在其他设备登录，请重新登录';
export const LOGOUT_FAILED_MESSAGE = '已清除本机登录状态，但服务端退出请求失败，请刷新页面后重试';

type AuthFailureInput = {
  token?: string | null;
  message?: string;
};

export function AuthProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<AuthSession | null>(() => readStoredSession());
  const [authPrompt, setAuthPrompt] = useState('');
  const sessionRef = useRef<AuthSession | null>(session);
  const api = useMemo(
    () =>
      createAuthApi(
        createApiClient({
          getToken: () => session?.token,
        }),
      ),
    [session?.token],
  );
  const passkeyApi = useMemo(() => createPasskeyApi(createApiClient()), []);
  // Stable client for the shared-cookie endpoints (no bearer token attached).
  const ssoApi = useMemo(() => createAuthApi(createApiClient()), []);
  const agentApi = useMemo(
    () =>
      createAgentAuthApi(
        createApiClient({
          getToken: () => session?.token,
        }),
      ),
    [session?.token],
  );

  useEffect(() => {
    sessionRef.current = session;
  }, [session]);

  const hadSsoHintRef = useRef(false);
  const syncingSharedRef = useRef(false);
  const syncPendingRef = useRef(false);
  const suppressSsoSyncRef = useRef(false);
  // Monotonic generation for local auth state. Shared-session probes capture
  // it before the request and drop stale 200/401 responses after any local
  // login, logout, session adoption or storage sync changed the generation.
  const authEpochRef = useRef(0);

  const syncSharedSession = useCallback(async (failureMessage?: string) => {
    if (suppressSsoSyncRef.current) {
      return;
    }
    if (syncingSharedRef.current) {
      syncPendingRef.current = true;
      return;
    }
    if (hasSsoHint()) {
      hadSsoHintRef.current = true;
      syncingSharedRef.current = true;
      const epoch = authEpochRef.current;
      const requestedToken = sessionRef.current?.token ?? null;
      try {
        const response = await ssoApi.getSharedSession();
        if (authEpochRef.current !== epoch) {
          return;
        }
        if ((sessionRef.current?.token ?? null) !== requestedToken) {
          return;
        }
        const next = toSession(response);
        if (!sessionRef.current || sessionRef.current.token !== next.token) {
          // SSO bootstrap / re-login on the sibling origin: adopt without the
          // post-login passkey prompt or navigation.
          writeStoredSession(next);
          sessionRef.current = next;
          authEpochRef.current += 1;
          setAuthPrompt('');
          setSession(next);
        }
      } catch (error) {
        if (error instanceof ApiError && error.status === 401) {
          if (authEpochRef.current !== epoch) {
            return;
          }
          if (!sessionRef.current || (sessionRef.current.token ?? null) !== requestedToken) {
            return;
          }
          // The shared browser session is gone (logout elsewhere or expired).
          clearStoredSession();
          sessionRef.current = null;
          authEpochRef.current += 1;
          setSession(null);
          if (failureMessage !== undefined) {
            setAuthPrompt(failureMessage.trim() || KICKED_SESSION_MESSAGE);
          }
        }
      } finally {
        syncingSharedRef.current = false;
        if (syncPendingRef.current) {
          syncPendingRef.current = false;
          void syncSharedSession();
        }
      }
      return;
    }
    if (hadSsoHintRef.current && sessionRef.current) {
      // The marker cookie disappeared after a logout on the other origin.
      clearStoredSession();
      sessionRef.current = null;
      authEpochRef.current += 1;
      setSession(null);
    }
  }, [ssoApi]);

  useEffect(() => {
    void syncSharedSession();
    const onFocus = () => void syncSharedSession();
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        void syncSharedSession();
      }
    };
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisibility);
    const timer = window.setInterval(onFocus, 30_000);
    return () => {
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisibility);
      window.clearInterval(timer);
    };
  }, [syncSharedSession]);

  async function register(input: RegisterInput) {
    const response = await api.register(input);
    // The signup consumed the first-touch record; a later account created in
    // this browser starts a fresh first-touch capture.
    clearSignupAttribution();
    return persistSession(toSession(response, input.displayName));
  }

  async function requestRegistrationEmailCode(email: string) {
    return api.requestRegistrationEmailCode(email);
  }

  async function sendLoginEmailCode(email: string) {
    return api.sendLoginEmailCode(email);
  }

  async function loginWithEmailCode(email: string, code: string) {
    const response = await api.loginWithEmailCode(email, code);
    return persistSession(toSession(response));
  }

  async function loginReviewer(email: string, password: string) {
    const response = await api.loginReviewer(email, password);
    // Defence in depth: only a test-account session may be persisted from the
    // reviewer login route; admin/other sessions are rejected before storage.
    if (response.account_type !== 'test') {
      throw new ApiError({
        code: 'UNAUTHENTICATED',
        message: 'invalid email or password',
        status: 401,
        data: null,
      });
    }
    // Review sign-in should not prompt the reviewer test account to add a
    // passkey right after login; the normal session itself is unchanged.
    return persistSession(toSession(response), { promptPasskey: false });
  }

  async function loginWithPasskey() {
    const response = await runPasskeyLogin(passkeyApi);
    return persistSession(toSession(response));
  }

  async function startGoogleLogin() {
    const started = await ssoApi.startGoogle(window.location.origin);
    window.location.assign(started.authorization_url);
  }

  async function startGitHubLogin() {
    const started = await ssoApi.startGitHub(window.location.origin);
    window.location.assign(started.authorization_url);
  }

  async function completeGoogleLogin(input: SocialExchangeRequest) {
    const response = await api.exchangeGoogle(input);
    clearSignupAttribution();
    return { session: persistSession(toSession(response)), returnOrigin: response.return_origin };
  }

  async function completeGitHubLogin(input: SocialExchangeRequest) {
    const response = await api.exchangeGitHub(input);
    clearSignupAttribution();
    return { session: persistSession(toSession(response)), returnOrigin: response.return_origin };
  }

  async function loginAgent(input: AgentLoginInput) {
    const response = await agentApi.login(input);
    return persistSession(toSession(response));
  }

  async function registerAgent(input: AgentRegisterRequest) {
    return agentApi.register(input);
  }

  async function verifyAgentEmail(email: string, code: string) {
    return agentApi.verifyEmail({ email, code });
  }

  async function resendAgentVerification(email: string) {
    return agentApi.resendVerification(email);
  }

  async function requestAgentPasswordReset(email: string) {
    return agentApi.forgotPassword(email);
  }

  async function resetAgentPassword(email: string, code: string, password: string) {
    return agentApi.resetPassword({ email, code, password });
  }

  function logout() {
    const token = sessionRef.current?.token ?? null;
    // Do not let the SSO poll re-adopt the session while the revoke request is
    // in flight (the cookie is cleared by the server response).
    suppressSsoSyncRef.current = true;
    authEpochRef.current += 1;
    clearStoredSession();
    sessionRef.current = null;
    setAuthPrompt('');
    setSession(null);
    // Revoke the browser session and clear the shared agtim.io cookies so the
    // sibling origin signs out too. Local logout already happened; if the
    // revoke fails, surface it instead of silently pretending logout succeeded.
    void ssoApi
      .logout(token)
      .then(() => {
        suppressSsoSyncRef.current = false;
      })
      .catch(() => {
        // Keep SSO sync suppressed until the next explicit sign-in so a
        // still-valid shared cookie cannot silently log this tab back in.
        setAuthPrompt(LOGOUT_FAILED_MESSAGE);
      });
  }

  const handleAuthFailure = useCallback((input: AuthFailureInput = {}) => {
    const currentSession = sessionRef.current;
    if (!currentSession) {
      return;
    }
    const failedToken = input.token ?? null;
    // The comparison applies even for a tokenless (null) request so a delayed
    // 401 from before a newer login cannot clear that newer session.
    if (failedToken !== currentSession.token) {
      return;
    }
    if (hasSsoHint()) {
      // A stale local token may have failed while the shared cookie already
      // holds a valid newer session; resync before clearing the local session.
      void syncSharedSession(input.message ?? '');
      return;
    }

    clearStoredSession();
    sessionRef.current = null;
    authEpochRef.current += 1;
    setSession(null);
    setAuthPrompt(input.message?.trim() || KICKED_SESSION_MESSAGE);
  }, [syncSharedSession]);

  function updateSessionUser(input: Partial<AuthUser>) {
    setSession((current) => {
      if (!current) {
        return current;
      }
      const nextSession = {
        ...current,
        user: {
          ...current.user,
          ...input,
          displayName: input.displayName || current.user.displayName,
        },
      };
      writeStoredSession(nextSession);
      sessionRef.current = nextSession;
      return nextSession;
    });
  }

  function persistSession(nextSession: AuthSession, options: { promptPasskey?: boolean } = {}) {
    // Only an actual sign-in should evaluate the post-login passkey prompt.
    // A refreshed/recovered session must not prompt again.
    if (options.promptPasskey !== false) {
      sessionStorage.setItem('agents-im.passkey.prompt.pending.v1', '1');
    }
    suppressSsoSyncRef.current = false;
    authEpochRef.current += 1;
    writeStoredSession(nextSession);
    sessionRef.current = nextSession;
    setAuthPrompt('');
    setSession(nextSession);
    return nextSession;
  }

  const syncSharedSessionFromToken = useCallback(
    async (token: string) => ssoApi.syncSharedSession(token),
    [ssoApi],
  );

  const value = useMemo(
    () => ({
      session,
      authPrompt,
      register,
      loginWithPasskey,
      requestRegistrationEmailCode,
      sendLoginEmailCode,
      loginWithEmailCode,
      startGoogleLogin,
      startGitHubLogin,
      loginReviewer,
      completeGoogleLogin,
      completeGitHubLogin,
      loginAgent,
      registerAgent,
      verifyAgentEmail,
      resendAgentVerification,
      requestAgentPasswordReset,
      resetAgentPassword,
      updateSessionUser,
      syncSharedSessionFromToken,
      logout,
      handleAuthFailure,
    }),
    [
      authPrompt,
      handleAuthFailure,
      session,
      register,
      loginWithPasskey,
      requestRegistrationEmailCode,
      sendLoginEmailCode,
      loginWithEmailCode,
      startGoogleLogin,
      startGitHubLogin,
      loginReviewer,
      completeGoogleLogin,
      completeGitHubLogin,
      loginAgent,
      registerAgent,
      verifyAgentEmail,
      resendAgentVerification,
      requestAgentPasswordReset,
      resetAgentPassword,
      syncSharedSessionFromToken,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error('useAuth must be used within AuthProvider');
  }
  return context;
}

export function authErrorMessage(error: unknown) {
  if (error instanceof ApiError) {
    if (isRawTokenAuthMessage(error.message)) {
      return KICKED_SESSION_MESSAGE;
    }
    return error.message;
  }
  if (error instanceof Error) {
    return error.message;
  }
  return '请求失败，请稍后重试';
}

function isRawTokenAuthMessage(message: string) {
  const normalized = message.toLowerCase();
  return (
    normalized.includes('invalid or missing bearer token') ||
    normalized.includes('token session is not active') ||
    normalized.includes('session inactive') ||
    normalized.includes('session invalid') ||
    normalized.includes('session replaced')
  );
}

function toSession(response: AuthResponse, displayNameFallback?: string): AuthSession {
  return {
    token: response.token,
    expiresAt: response.expires_at,
    user: {
      userId: response.user_id,
      email: response.email,
      displayName: response.display_name || response.name || displayNameFallback || emailHandle(response.email),
      name: response.name,
      gender: response.gender,
      birth_date: response.birth_date,
      region: response.region,
      accountType: response.account_type,
      avatarMediaId: response.avatar_media_id,
      avatarUrl: response.avatar_url,
    },
  };
}
