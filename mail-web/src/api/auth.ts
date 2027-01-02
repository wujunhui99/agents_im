import { ApiError, type ApiClient } from './client';
import { getLocale, translate } from '../i18n';
import { socialAttributionQuery } from '../utils/signupAttribution';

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
  /** Origin that started the social login when it differs from the completion page. */
  return_origin?: string;
};

export type EmailCodeResponse = {
  email: string;
  expire_minutes: number;
};

export type OAuthProvider = 'google' | 'github';

export type SocialExchangeRequest = {
  code: string;
  state: string;
  error?: string;
};

export type SocialStartResponse = {
  authorization_url: string;
  expires_at?: string;
};

function startSocialPath(provider: OAuthProvider, returnTo?: string): string {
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

export function createAuthApi(client: ApiClient, fetchImpl: typeof fetch = fetch) {
  async function startSocial(provider: OAuthProvider, returnTo?: string): Promise<SocialStartResponse> {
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
            : response.statusText || translate(getLocale(), 'api.auth.startFailed'),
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
    startGoogle(returnTo?: string): Promise<SocialStartResponse> {
      return startSocial('google', returnTo);
    },
    startGitHub(returnTo?: string): Promise<SocialStartResponse> {
      return startSocial('github', returnTo);
    },
    /** Exchanges the provider code and state issued at the SPA completion page. */
    exchangeGoogle(input: SocialExchangeRequest): Promise<AuthResponse> {
      return client.post<AuthResponse>('/c/auth/google/exchange', input, { auth: false });
    },
    exchangeGitHub(input: SocialExchangeRequest): Promise<AuthResponse> {
      return client.post<AuthResponse>('/c/auth/github/exchange', input, { auth: false });
    },
    /** Reads the shared HttpOnly SSO cookie (agtim.io / mail.agtim.io). */
    getSharedSession(): Promise<AuthResponse> {
      return client.get<AuthResponse>('/c/auth/session', { auth: false });
    },
    /** Revokes the active session and clears the shared SSO cookies. */
    logout(token?: string | null): Promise<unknown> {
      return client.post('/c/auth/logout', {}, { auth: false, token: token ?? null });
    },
  };
}

export type AuthApi = ReturnType<typeof createAuthApi>;
