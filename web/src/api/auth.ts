import { createApiClient, type ApiClient } from './client';

export type AuthResponse = {
  user_id: string;
  email: string;
  display_name?: string;
  name?: string;
  gender?: string;
  birth_date?: string;
  region?: string;
  account_type?: 'user' | 'agent' | 'admin';
  avatar_media_id?: string;
  avatar_url?: string;
  token: string;
  expires_at?: string;
};

export type LoginRequest = {
  email: string;
  password: string;
};

export type RegisterRequest = LoginRequest & {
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
  login(input: LoginRequest): Promise<AuthResponse>;
  register(input: RegisterRequest): Promise<AuthResponse>;
  requestRegistrationEmailCode(email: string): Promise<RegistrationEmailCodeData>;
  sendLoginEmailCode(email: string): Promise<LoginEmailCodeData>;
  loginWithEmailCode(email: string, code: string): Promise<AuthResponse>;
  /** Set a new password with the Bearer token from a fresh email-code login. */
  resetPassword(password: string, token: string): Promise<unknown>;
  exchangeGoogle(code: string): Promise<AuthResponse>;
  exchangeGitHub(code: string): Promise<AuthResponse>;
  /** Reads the shared HttpOnly SSO cookie (agtim.io / mail.agtim.io). */
  getSharedSession(): Promise<AuthResponse>;
  /** Revokes the active session and clears the shared SSO cookies. */
  logout(token?: string | null): Promise<unknown>;
};

export function createAuthApi(api: ApiClient = createApiClient()): AuthApi {
  return {
    login(input) {
      return api.post<AuthResponse>(
        '/auth/login',
        { email: input.email, password: input.password },
        { auth: false },
      );
    },
    register(input) {
      return api.post<AuthResponse>(
        '/auth/register',
        {
          email: input.email,
          email_verification_code: input.emailVerificationCode,
          password: input.password,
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
    resetPassword(password, token) {
      return api.post('/auth/password', { password }, { token });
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
    logout(token) {
      return api.post('/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}
