import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {
  createApiClient,
  createAuthApi,
  createMailApiBundle,
  isAuthFailureError,
  type ApiError,
  type EmailCodeResponse,
  type MailApiBundle,
  type OAuthProvider,
  type SocialExchangeRequest,
} from '../api';
import { useI18n } from '../i18n';
import { useNavigate } from '../router';
import {
  clearStoredSession,
  createSessionFromAuth,
  isSessionExpired,
  MAIL_AUTH_STORAGE_KEY,
  readStoredSession,
  writeStoredSession,
  type MailSession,
} from './session';
import { hasSsoHint } from './sso';
import { clearSignupAttribution } from '../utils/signupAttribution';

type AuthContextValue = {
  session: MailSession | null;
  api: MailApiBundle;
  /** One-off message shown on the auth screen (e.g. expired session). */
  notice: string | null;
  clearNotice: () => void;
  requestLoginCode: (email: string) => Promise<EmailCodeResponse>;
  codeLogin: (email: string, code: string) => Promise<void>;
  startOAuthLogin: (provider: OAuthProvider) => Promise<void>;
  completeOAuthLogin: (
    provider: OAuthProvider,
    input: SocialExchangeRequest,
  ) => Promise<{ returnOrigin?: string }>;
  logout: () => void;
};

const AuthContext = createContext<AuthContextValue | null>(null);

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) {
    throw new Error('useAuth must be used inside AuthProvider');
  }
  return value;
}

export function AuthProvider({
  children,
  api: injectedApi,
}: {
  children: ReactNode;
  api?: MailApiBundle;
}) {
  const { t } = useI18n();
  const [session, setSession] = useState<MailSession | null>(() => readStoredSession());
  const [notice, setNotice] = useState<string | null>(null);
  const navigate = useNavigate();
  const sessionRef = useRef<MailSession | null>(session);
  const suppressSsoSyncRef = useRef(false);
  // Monotonic generation for local auth state. Shared-session probes capture
  // it before the request and drop stale 200/401 responses after any local
  // login, logout, session adoption or storage sync changed the generation.
  const authEpochRef = useRef(0);
  sessionRef.current = session;

  const expireSession = useCallback(
    (message?: string | null) => {
      authEpochRef.current += 1;
      clearStoredSession();
      sessionRef.current = null;
      setSession(null);
      if (message === undefined) {
        setNotice(t('auth.notice.expired'));
      } else if (message) {
        setNotice(message);
      }
    },
    [t],
  );

  const adoptSession = useCallback(
    (next: MailSession, options: { navigateHome?: boolean } = {}) => {
      suppressSsoSyncRef.current = false;
      authEpochRef.current += 1;
      writeStoredSession(next);
      sessionRef.current = next;
      setSession(next);
      setNotice(null);
      if (options.navigateHome && window.location.pathname !== '/') {
        navigate('/', { replace: true });
      }
    },
    [navigate],
  );

  // Assigned once syncSharedSession is defined below. Auth failures call it to
  // adopt a newer shared SSO cookie before giving up on the local session.
  const syncSharedSessionRef = useRef<() => Promise<void>>(async () => {});

  const onAuthFailure = useCallback(
    (_error: ApiError, failedToken: string | null) => {
      const current = sessionRef.current;
      if (!current) {
        return;
      }
      // A request sent with an older (or tokenless/null) credential must not
      // clear a newer session that was just adopted from the shared SSO cookie.
      if ((failedToken ?? null) !== current.token) {
        return;
      }
      if (hasSsoHint()) {
        void syncSharedSessionRef.current();
        return;
      }
      expireSession(t('auth.notice.invalid'));
    },
    [expireSession, t],
  );

  const api = useMemo<MailApiBundle>(() => {
    if (injectedApi) {
      return injectedApi;
    }
    return createMailApiBundle({
      getToken: () => {
        const current = sessionRef.current;
        if (!current || isSessionExpired(current)) {
          return null;
        }
        return current.token;
      },
      onAuthFailure,
    });
  }, [injectedApi, onAuthFailure]);

  // OAuth start/exchange live on the same origin:
  // mail.agtim.io (and agtim.io) serve /c/auth/{google,github}/{start,exchange}.
  const oauthApi = useMemo(
    () => createAuthApi(createApiClient({ baseUrl: '', getToken: () => null })),
    [],
  );

  // Expire on the exact deadline instead of waiting for the next request.
  useEffect(() => {
    if (!session?.expiresAt) {
      return;
    }
    const expiresAt = Date.parse(session.expiresAt);
    if (!Number.isFinite(expiresAt)) {
      return;
    }
    const remaining = expiresAt - Date.now();
    if (remaining <= 0) {
      expireSession();
      return;
    }
    const timer = window.setTimeout(() => expireSession(), Math.min(remaining, 2_147_483_647));
    return () => window.clearTimeout(timer);
  }, [session, expireSession]);

  // Keep multiple tabs in sync (login / logout elsewhere).
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== MAIL_AUTH_STORAGE_KEY && event.key !== null) {
        return;
      }
      authEpochRef.current += 1;
      const next = readStoredSession();
      sessionRef.current = next;
      setSession(next);
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  // Shared SSO: adopt a session created on agtim.io (or a re-login there) from
  // the HttpOnly agtim.io cookie; clear the local session when that cookie's
  // marker disappears after a logout on the sibling origin.
  const hadSsoHintRef = useRef(false);
  const syncingSharedRef = useRef(false);
  const syncPendingRef = useRef(false);
  const syncSharedSession = useCallback(async () => {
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
        const response = await api.auth.getSharedSession();
        if (authEpochRef.current !== epoch) {
          return;
        }
        if ((sessionRef.current?.token ?? null) !== requestedToken) {
          return;
        }
        const next = createSessionFromAuth(response);
        if (!sessionRef.current || sessionRef.current.token !== next.token) {
          adoptSession(next);
        }
      } catch (error) {
        if (isAuthFailureError(error) && sessionRef.current) {
          if (authEpochRef.current !== epoch) {
            return;
          }
          if ((sessionRef.current.token ?? null) !== requestedToken) {
            return;
          }
          authEpochRef.current += 1;
          clearStoredSession();
          sessionRef.current = null;
          setSession(null);
          setNotice(t('auth.notice.changed'));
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
      authEpochRef.current += 1;
      clearStoredSession();
      sessionRef.current = null;
      setSession(null);
      setNotice(t('auth.notice.signedOut'));
    }
  }, [adoptSession, api, t]);
  syncSharedSessionRef.current = syncSharedSession;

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

  const finishAuthentication = useCallback(
    (next: MailSession) => {
      adoptSession(next, { navigateHome: true });
    },
    [adoptSession],
  );

  const requestLoginCode = useCallback(
    (email: string) => api.auth.requestLoginCode(email),
    [api],
  );

  const codeLogin = useCallback(
    async (email: string, code: string) => {
      const response = await api.auth.loginWithEmailCode(email, code);
      finishAuthentication(createSessionFromAuth(response));
    },
    [api, finishAuthentication],
  );

  const startOAuthLogin = useCallback(
    async (provider: OAuthProvider) => {
      const returnTo = `${window.location.origin}/`;
      const started =
        provider === 'google'
          ? await oauthApi.startGoogle(returnTo)
          : await oauthApi.startGitHub(returnTo);
      window.location.assign(started.authorization_url);
    },
    [oauthApi],
  );

  const completeOAuthLogin = useCallback(
    async (provider: OAuthProvider, input: SocialExchangeRequest) => {
      const response =
        provider === 'google'
          ? await oauthApi.exchangeGoogle(input)
          : await oauthApi.exchangeGitHub(input);
      clearSignupAttribution();
      adoptSession(createSessionFromAuth(response));
      return { returnOrigin: response.return_origin };
    },
    [oauthApi, adoptSession],
  );

  const logout = useCallback(() => {
    const token = sessionRef.current?.token ?? null;
    // Do not let the SSO poll re-adopt the session while the revoke request is
    // in flight (the cookie is cleared by the server response).
    suppressSsoSyncRef.current = true;
    authEpochRef.current += 1;
    clearStoredSession();
    sessionRef.current = null;
    setSession(null);
    setNotice(null);
    // Revoke the shared browser session and clear the agtim.io cookies so
    // agtim.io signs out too. Local logout already succeeded; ignore failures.
    void api.auth
      .logout(token)
      .catch(() => {
        setNotice(t('auth.notice.logoutFailed'));
      })
      .finally(() => {
        // Always re-enable shared-session sync after the revoke settles, even
        // when the request failed, so the tab is not stuck until reload.
        suppressSsoSyncRef.current = false;
      });
  }, [api, t]);

  const clearNotice = useCallback(() => setNotice(null), []);

  const value = useMemo<AuthContextValue>(
    () => ({
      session,
      api,
      notice,
      clearNotice,
      requestLoginCode,
      codeLogin,
      startOAuthLogin,
      completeOAuthLogin,
      logout,
    }),
    [
      session,
      api,
      notice,
      clearNotice,
      requestLoginCode,
      codeLogin,
      startOAuthLogin,
      completeOAuthLogin,
      logout,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export { isAuthFailureError };
