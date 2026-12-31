import type { ApiClient } from './client';

/** Shared browser-session device slot (same JWT session as agtim.io). */
export const AUTH_DEVICE = 'web';

export type AuthResponse = {
  user_id: string;
  email: string;
  display_name?: string;
  name?: string;
  account_type?: string;
  token: string;
  expires_at?: string;
};

export type EmailCodeResponse = {
  email: string;
  expire_minutes: number;
};

export type OAuthProvider = 'google' | 'github';

export function createAuthApi(client: ApiClient) {
  return {
    requestLoginCode(email: string): Promise<EmailCodeResponse> {
      return client.post<EmailCodeResponse>('/auth/login/email-code', { email }, { auth: false });
    },
    loginWithEmailCode(email: string, code: string): Promise<AuthResponse> {
      return client.post<AuthResponse>(
        '/auth/login/with-email-code',
        { email, code, device: AUTH_DEVICE },
        { auth: false },
      );
    },
    /** Exchanges the one-time code issued by the agtim.io OAuth callback. */
    exchangeGoogle(code: string): Promise<AuthResponse> {
      return client.post<AuthResponse>('/auth/google/exchange', { code }, { auth: false });
    },
    exchangeGitHub(code: string): Promise<AuthResponse> {
      return client.post<AuthResponse>('/auth/github/exchange', { code }, { auth: false });
    },
    /** Reads the shared HttpOnly SSO cookie (agtim.io / mail.agtim.io). */
    getSharedSession(): Promise<AuthResponse> {
      return client.get<AuthResponse>('/auth/session', { auth: false });
    },
    /** Revokes the active session and clears the shared SSO cookies. */
    logout(token?: string | null): Promise<unknown> {
      return client.post('/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}

export type AuthApi = ReturnType<typeof createAuthApi>;
