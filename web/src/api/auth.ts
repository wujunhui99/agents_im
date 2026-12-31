import { createApiClient, type ApiClient } from './client';

export type AuthResponse = {
  user_id: string;
  email: string;
  display_name?: string;
  name?: string;
  gender?: string;
  birth_date?: string;
  region?: string;
  account_type?: 'user' | 'agent' | 'admin' | 'test';
  avatar_media_id?: string;
  avatar_url?: string;
  token: string;
  expires_at?: string;
};

export type RegisterRequest = {
  email: string;
  emailVerificationCode: string;
  displayName: string;
};

export type RegistrationEmailCodeData = {
  email: string;
  expire_minutes: number;
};

export type LoginEmailCodeData = {
  email: string;
  expire_minutes: number;
};

export type AuthApi = {
  register(input: RegisterRequest): Promise<AuthResponse>;
  requestRegistrationEmailCode(email: string): Promise<RegistrationEmailCodeData>;
  sendLoginEmailCode(email: string): Promise<LoginEmailCodeData>;
  loginWithEmailCode(email: string, code: string): Promise<AuthResponse>;
  /** Env-gated reviewer test-account password login (issue #796). */
  loginReviewer(email: string, password: string): Promise<AuthResponse>;
  exchangeGoogle(code: string): Promise<AuthResponse>;
  exchangeGitHub(code: string): Promise<AuthResponse>;
  /** Reads the shared HttpOnly SSO cookie (agtim.io / mail.agtim.io). */
  getSharedSession(): Promise<AuthResponse>;
  /** Validates an existing local session token and writes the shared cookies. */
  syncSharedSession(token: string): Promise<AuthResponse>;
  /** Revokes the active session and clears the shared SSO cookies. */
  logout(token?: string | null): Promise<unknown>;
};

export function createAuthApi(api: ApiClient = createApiClient()): AuthApi {
  return {
    register(input) {
      return api.post<AuthResponse>(
        '/auth/register',
        {
          email: input.email,
          email_verification_code: input.emailVerificationCode,
          display_name: input.displayName,
        },
        { auth: false },
      );
    },
    requestRegistrationEmailCode(email) {
      return api.post<RegistrationEmailCodeData>('/auth/register/email-code', { email }, { auth: false });
    },
    sendLoginEmailCode(email) {
      return api.post<LoginEmailCodeData>('/auth/login/email-code', { email }, { auth: false });
    },
    loginWithEmailCode(email, code) {
      return api.post<AuthResponse>(
        '/auth/login/with-email-code',
        { email, code },
        { auth: false },
      );
    },
    loginReviewer(email, password) {
      return api.post<AuthResponse>(
        '/auth/login/reviewer',
        { email, password },
        { auth: false },
      );
    },
    exchangeGoogle(code) {
      return api.post<AuthResponse>('/auth/google/exchange', { code }, { auth: false });
    },
    exchangeGitHub(code) {
      return api.post<AuthResponse>('/auth/github/exchange', { code }, { auth: false });
    },
    getSharedSession() {
      return api.get<AuthResponse>('/auth/session', { auth: false });
    },
    syncSharedSession(token: string) {
      return api.get<AuthResponse>('/auth/session', { auth: false, token });
    },
    logout(token) {
      return api.post('/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}
