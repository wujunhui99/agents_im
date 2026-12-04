import { createApiClient, type ApiClient } from './client';
import type { AuthResponse } from './auth';

export type AgentRegisterRequest = {
  email: string;
  password: string;
  displayName: string;
  description?: string;
  capabilities?: string[];
};

export type AgentRegisterResponse = {
  user_id: string;
  email: string;
  display_name?: string;
  account_type: string;
  client_id: string;
  client_secret: string;
  scopes: string;
  email_verified: boolean;
  expire_minutes: number;
};

export type AgentVerifyEmailResponse = {
  user_id: string;
  email: string;
  email_verified: boolean;
};

export type AgentEmailCodeData = {
  email: string;
  expire_minutes: number;
};

export type AgentResetPasswordData = {
  reset: boolean;
};

export type AgentAuthApi = {
  register(input: AgentRegisterRequest): Promise<AgentRegisterResponse>;
  login(input: { email: string; password: string }): Promise<AuthResponse>;
  verifyEmail(input: { email: string; code: string }): Promise<AgentVerifyEmailResponse>;
  resendVerification(email: string): Promise<AgentEmailCodeData>;
  forgotPassword(email: string): Promise<AgentEmailCodeData>;
  resetPassword(input: { email: string; code: string; password: string }): Promise<AgentResetPasswordData>;
};

export function createAgentAuthApi(api: ApiClient = createApiClient()): AgentAuthApi {
  return {
    register(input) {
      return api.post<AgentRegisterResponse>(
        '/agent/auth/register',
        {
          email: input.email,
          password: input.password,
          display_name: input.displayName,
          description: input.description,
          capabilities: input.capabilities,
        },
        { auth: false },
      );
    },
    login(input) {
      return api.post<AuthResponse>(
        '/agent/auth/login',
        { email: input.email, password: input.password },
        { auth: false },
      );
    },
    verifyEmail(input) {
      return api.post<AgentVerifyEmailResponse>(
        '/agent/auth/verify-email',
        { email: input.email, code: input.code },
        { auth: false },
      );
    },
    resendVerification(email) {
      return api.post<AgentEmailCodeData>('/agent/auth/resend-verification', { email }, { auth: false });
    },
    forgotPassword(email) {
      return api.post<AgentEmailCodeData>('/agent/auth/forgot-password', { email }, { auth: false });
    },
    resetPassword(input) {
      return api.post<AgentResetPasswordData>(
        '/agent/auth/reset-password',
        { email: input.email, code: input.code, password: input.password },
        { auth: false },
      );
    },
  };
}
