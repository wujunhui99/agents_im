import { ApiError, createApiClient, type ApiClient } from './client';
import { signupAttributionPayload, socialAttributionQuery } from '../utils/signupAttribution';

/** Shared browser-session device slot (same JWT session as mail.agtim.io). */
export const AUTH_DEVICE = 'web';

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
  /** Origin that started the social login when it differs from the completion page. */
  return_origin?: string;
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

export type SocialExchangeRequest = {
  code: string;
  state: string;
  error?: string;
};

export type SocialStartResponse = {
  authorization_url: string;
  expires_at?: string;
};

export type AuthApi = {
  register(input: RegisterRequest): Promise<AuthResponse>;
  requestRegistrationEmailCode(email: string): Promise<RegistrationEmailCodeData>;
  sendLoginEmailCode(email: string): Promise<LoginEmailCodeData>;
  loginWithEmailCode(email: string, code: string): Promise<AuthResponse>;
  /** Starts Google login: GET /c/auth/google/start returns the provider URL as JSON. */
  startGoogle(returnTo?: string): Promise<SocialStartResponse>;
  /** Starts GitHub login: GET /c/auth/github/start returns the provider URL as JSON. */
  startGitHub(returnTo?: string): Promise<SocialStartResponse>;
  /** Env-gated reviewer test-account password login (issue #796). */
  loginReviewer(email: string, password: string): Promise<AuthResponse>;
  exchangeGoogle(input: SocialExchangeRequest): Promise<AuthResponse>;
  exchangeGitHub(input: SocialExchangeRequest): Promise<AuthResponse>;
  /** Reads the shared HttpOnly SSO cookie (agtim.io / mail.agtim.io). */
  getSharedSession(): Promise<AuthResponse>;
  /** Validates an existing local session token and writes the shared cookies. */
  syncSharedSession(token: string): Promise<AuthResponse>;
  /** Revokes the active session and clears the shared SSO cookies. */
  logout(token?: string | null): Promise<unknown>;
};

type SocialProvider = 'google' | 'github';

function startSocialPath(provider: SocialProvider, returnTo?: string): string {
  const origin = returnTo?.trim() || (typeof window === 'undefined' ? '' : window.location.origin);
  const params = new URLSearchParams();
  if (origin) {
    params.set('return_to', origin);
  }
  for (const [key, value] of Object.entries(socialAttributionQuery())) {
    if (value) {
      params.set(key, value);
    }
  }
  const query = params.toString();
  return `/c/auth/${provider}/start${query ? `?${query}` : ''}`;
}

export function createAuthApi(
  api: ApiClient = createApiClient(),
  fetchImpl: typeof fetch = fetch,
): AuthApi {
  async function startSocial(provider: SocialProvider, returnTo?: string): Promise<SocialStartResponse> {
    const response = await fetchImpl(startSocialPath(provider, returnTo), {
      method: 'GET',
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
    });
    let payload: unknown;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    const record =
      payload && typeof payload === 'object' ? (payload as Record<string, unknown>) : null;
    const authorizationUrl = record?.authorization_url;
    if (!response.ok || typeof authorizationUrl !== 'string' || authorizationUrl.trim() === '') {
      throw new ApiError({
        code: typeof record?.code === 'string' ? record.code : `HTTP_${response.status}`,
        message:
          typeof record?.message === 'string' && record.message
            ? record.message
            : response.statusText || 'Failed to start login',
        status: response.status,
        data: record?.data ?? null,
      });
    }
    return {
      authorization_url: authorizationUrl,
      ...(typeof record?.expires_at === 'string' ? { expires_at: record.expires_at } : {}),
    };
  }

  return {
    register(input) {
      return api.post<AuthResponse>(
        '/c/auth/register',
        {
          email: input.email,
          email_verification_code: input.emailVerificationCode,
          display_name: input.displayName,
          device: AUTH_DEVICE,
          ...signupAttributionPayload(),
        },
        { auth: false },
      );
    },
    requestRegistrationEmailCode(email) {
      return api.post<RegistrationEmailCodeData>('/c/auth/register/email-code', { email }, { auth: false });
    },
    sendLoginEmailCode(email) {
      return api.post<LoginEmailCodeData>('/c/auth/login/email-code', { email }, { auth: false });
    },
    loginWithEmailCode(email, code) {
      return api.post<AuthResponse>(
        '/c/auth/login/with-email-code',
        { email, code, device: AUTH_DEVICE },
        { auth: false },
      );
    },
    startGoogle(returnTo) {
      return startSocial('google', returnTo);
    },
    startGitHub(returnTo) {
      return startSocial('github', returnTo);
    },
    loginReviewer(email, password) {
      return api.post<AuthResponse>(
        '/c/auth/login/reviewer',
        { email, password, device: AUTH_DEVICE },
        { auth: false },
      );
    },
    exchangeGoogle(input) {
      return api.post<AuthResponse>('/c/auth/google/exchange', input, { auth: false });
    },
    exchangeGitHub(input) {
      return api.post<AuthResponse>('/c/auth/github/exchange', input, { auth: false });
    },
    getSharedSession() {
      return api.get<AuthResponse>('/c/auth/session', { auth: false });
    },
    syncSharedSession(token: string) {
      return api.get<AuthResponse>('/c/auth/session', { auth: false, token });
    },
    logout(token) {
      return api.post('/c/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}
