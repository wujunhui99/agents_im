import type { ApiClient } from './client';

export const AUTH_DEVICE = 'mail-web';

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

export type RegisterInput = {
  email: string;
  email_verification_code: string;
  password: string;
  display_name: string;
};

export function createAuthApi(client: ApiClient) {
  return {
    login(email: string, password: string): Promise<AuthResponse> {
      return client.post<AuthResponse>(
        '/auth/login',
        { email, password, device: AUTH_DEVICE },
        { auth: false },
      );
    },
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
    requestRegisterCode(email: string): Promise<EmailCodeResponse> {
      return client.post<EmailCodeResponse>('/auth/register/email-code', { email }, { auth: false });
    },
    register(input: RegisterInput): Promise<AuthResponse> {
      return client.post<AuthResponse>(
        '/auth/register',
        {
          email: input.email,
          email_verification_code: input.email_verification_code,
          password: input.password,
          display_name: input.display_name,
          device: AUTH_DEVICE,
        },
        { auth: false },
      );
    },
  };
}

export type AuthApi = ReturnType<typeof createAuthApi>;
