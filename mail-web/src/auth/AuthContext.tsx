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
  createMailApiBundle,
  isAuthFailureError,
  type ApiError,
  type EmailCodeResponse,
  type MailApiBundle,
  type RegisterInput,
} from '../api';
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

type AuthContextValue = {
  session: MailSession | null;
  api: MailApiBundle;
  /** One-off message shown on the auth screen (e.g. expired session). */
  notice: string | null;
  clearNotice: () => void;
  passwordLogin: (email: string, password: string) => Promise<void>;
  requestLoginCode: (email: string) => Promise<EmailCodeResponse>;
  codeLogin: (email: string, code: string) => Promise<void>;
  requestRegisterCode: (email: string) => Promise<EmailCodeResponse>;
  register: (input: RegisterInput) => Promise<void>;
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
  const [session, setSession] = useState<MailSession | null>(() => readStoredSession());
  const [notice, setNotice] = useState<string | null>(null);
  const navigate = useNavigate();
  const sessionRef = useRef<MailSession | null>(session);
  sessionRef.current = session;

  const expireSession = useCallback((message: string | null = '登录已过期，请重新登录。') => {
    clearStoredSession();
    sessionRef.current = null;
    setSession(null);
    if (message) {
      setNotice(message);
    }
  }, []);

  const onAuthFailure = useCallback(
    (_error: ApiError) => {
      expireSession('登录状态已失效，请重新登录。');
    },
    [expireSession],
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
      const next = readStoredSession();
      sessionRef.current = next;
      setSession(next);
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  const finishAuthentication = useCallback(
    (response: Parameters<typeof createSessionFromAuth>[0]) => {
      const next = createSessionFromAuth(response);
      writeStoredSession(next);
      sessionRef.current = next;
      setSession(next);
      setNotice(null);
      // Spec: after a successful login leave for `/` unless already there.
      if (window.location.pathname !== '/') {
        navigate('/', { replace: true });
      }
    },
    [navigate],
  );

  const passwordLogin = useCallback(
    async (email: string, password: string) => {
      const response = await api.auth.login(email, password);
      finishAuthentication(response);
    },
    [api, finishAuthentication],
  );

  const requestLoginCode = useCallback(
    (email: string) => api.auth.requestLoginCode(email),
    [api],
  );

  const codeLogin = useCallback(
    async (email: string, code: string) => {
      const response = await api.auth.loginWithEmailCode(email, code);
      finishAuthentication(response);
    },
    [api, finishAuthentication],
  );

  const requestRegisterCode = useCallback(
    (email: string) => api.auth.requestRegisterCode(email),
    [api],
  );

  const register = useCallback(
    async (input: RegisterInput) => {
      const response = await api.auth.register(input);
      finishAuthentication(response);
    },
    [api, finishAuthentication],
  );

  const logout = useCallback(() => {
    clearStoredSession();
    sessionRef.current = null;
    setSession(null);
    setNotice(null);
  }, []);

  const clearNotice = useCallback(() => setNotice(null), []);

  const value = useMemo<AuthContextValue>(
    () => ({
      session,
      api,
      notice,
      clearNotice,
      passwordLogin,
      requestLoginCode,
      codeLogin,
      requestRegisterCode,
      register,
      logout,
    }),
    [
      session,
      api,
      notice,
      clearNotice,
      passwordLogin,
      requestLoginCode,
      codeLogin,
      requestRegisterCode,
      register,
      logout,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export { isAuthFailureError };
