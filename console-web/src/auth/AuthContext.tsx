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
import { createApiClient } from '../api/client';
import { createConsoleAuthApi, type AuthResponse, type ConsoleAuthApi, type EmailCodeResponse } from '../api/auth';
import {
  clearStoredSession,
  CONSOLE_AUTH_STORAGE_KEY,
  createSessionFromAuth,
  isAdminAuthResponse,
  readStoredSession,
  writeStoredSession,
  type ConsoleSession,
} from './session';

export class ConsoleAuthError extends Error {
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.name = 'ConsoleAuthError';
    this.code = code;
  }
}

type AuthContextValue = {
  session: ConsoleSession | null;
  /** Translation key for a one-off login notice (expired/invalid session). */
  noticeKey: string | null;
  clearNotice: () => void;
  requestLoginCode: (email: string) => Promise<EmailCodeResponse>;
  loginWithEmailCode: (email: string, code: string) => Promise<ConsoleSession>;
  loginWithPassword: (email: string, password: string) => Promise<ConsoleSession>;
  logout: () => void;
  handleAuthFailure: (context?: unknown) => void;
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
  authApi: injectedAuthApi,
}: {
  children: ReactNode;
  authApi?: ConsoleAuthApi;
}) {
  const [session, setSession] = useState<ConsoleSession | null>(() => readStoredSession());
  const [noticeKey, setNoticeKey] = useState<string | null>(null);
  const sessionRef = useRef<ConsoleSession | null>(session);
  sessionRef.current = session;

  const authApi = useMemo<ConsoleAuthApi>(
    () =>
      injectedAuthApi ??
      createConsoleAuthApi(createApiClient({ getToken: () => null })),
    [injectedAuthApi],
  );

  const expireSession = useCallback((messageKey: string | null = 'console.session.expired') => {
    clearStoredSession();
    sessionRef.current = null;
    setSession(null);
    if (messageKey) {
      setNoticeKey(messageKey);
    }
  }, []);

  const handleAuthFailure = useCallback(
    (context?: unknown) => {
      const current = sessionRef.current;
      if (!current) {
        return;
      }
      // Only clear the console session when the failed request carried the
      // current console token. A stale or tokenless (null) late 401 must not
      // clear a newer console login.
      const failedToken =
        context && typeof context === 'object' && 'token' in context
          ? ((context as { token?: string | null }).token ?? null)
          : null;
      if (failedToken !== current.token) {
        return;
      }
      expireSession('console.session.expired');
    },
    [expireSession],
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

  // Keep multiple console tabs in sync (login / logout elsewhere). Only the
  // dedicated console storage key is observed; the main-web session and the
  // shared `.agtim.io` SSO cookie are never read or adopted.
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== CONSOLE_AUTH_STORAGE_KEY && event.key !== null) {
        return;
      }
      const next = readStoredSession();
      sessionRef.current = next;
      setSession(next);
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  const requestLoginCode = useCallback(
    (email: string) => authApi.requestLoginCode(email.trim()),
    [authApi],
  );

  const adoptAdminResponse = useCallback(
    async (response: AuthResponse) => {
      if (!isAdminAuthResponse(response)) {
        // Never persist or use a non-admin token. Revoke it best-effort so the
        // rejected login does not leave a live session behind.
        try {
          await authApi.logout(response.token);
        } catch {
          // Local rejection still stands even if revocation is unreachable.
        }
        throw new ConsoleAuthError('NOT_ADMIN', 'Administrator account required');
      }
      const next = createSessionFromAuth(response);
      writeStoredSession(next);
      sessionRef.current = next;
      setSession(next);
      setNoticeKey(null);
      return next;
    },
    [authApi],
  );

  const loginWithEmailCode = useCallback(
    async (email: string, code: string) =>
      adoptAdminResponse(await authApi.loginWithEmailCode(email.trim(), code.trim())),
    [authApi, adoptAdminResponse],
  );

  const loginWithPassword = useCallback(
    async (email: string, password: string) =>
      adoptAdminResponse(await authApi.loginWithPassword(email.trim(), password)),
    [authApi, adoptAdminResponse],
  );

  const logout = useCallback(() => {
    const token = sessionRef.current?.token ?? null;
    clearStoredSession();
    sessionRef.current = null;
    setSession(null);
    setNoticeKey(null);
    // Revoke the session server-side; local logout already succeeded.
    void authApi.logout(token).catch(() => undefined);
  }, [authApi]);

  const clearNotice = useCallback(() => setNoticeKey(null), []);

  const value = useMemo<AuthContextValue>(
    () => ({
      session,
      noticeKey,
      clearNotice,
      requestLoginCode,
      loginWithEmailCode,
      loginWithPassword,
      logout,
      handleAuthFailure,
    }),
    [
      session,
      noticeKey,
      clearNotice,
      requestLoginCode,
      loginWithEmailCode,
      loginWithPassword,
      logout,
      handleAuthFailure,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
