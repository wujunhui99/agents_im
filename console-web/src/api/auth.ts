import type { ApiClient } from './client';

/** Dedicated console session slot, isolated from the shared `web` browser slot. */
export const AUTH_DEVICE = 'console';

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

/**
 * Console authentication is administrator email + password (and email
 * verification code as a fallback). Only administrator accounts may sign in.
 * Third-party identity providers and the shared agtim.io SSO session are
 * deliberately absent: the console never adopts or exchanges another session.
 */
export function createConsoleAuthApi(client: ApiClient) {
  return {
    requestLoginCode(email: string): Promise<EmailCodeResponse> {
      return client.post<EmailCodeResponse>('/c/auth/login/email-code', { email }, { auth: false });
    },
    loginWithEmailCode(email: string, code: string): Promise<AuthResponse> {
      return client.post<AuthResponse>(
        '/c/auth/login/with-email-code',
        { email, code, device: AUTH_DEVICE },
        { auth: false },
      );
    },
    loginWithPassword(email: string, password: string): Promise<AuthResponse> {
      return client.post<AuthResponse>(
        '/c/auth/login/admin-password',
        { email, password, device: AUTH_DEVICE },
        { auth: false },
      );
    },
    /** Revokes the console login session on the server. */
    logout(token?: string | null): Promise<unknown> {
      return client.post('/c/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}

export type ConsoleAuthApi = ReturnType<typeof createConsoleAuthApi>;
