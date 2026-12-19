import { useAuth } from '../auth/AuthContext';
import { useI18n } from '../i18n';
import { getLocale, translate, type TFunction } from '../i18n';
import { OAuthCompletePage, oauthLoginErrorMessage } from './OAuthCompletePage';

const GOOGLE = 'Google';

type OAuthErrorKey =
  | 'access_denied'
  | 'invalid_request'
  | 'invalid_state'
  | 'unavailable'
  | 'invalid_token'
  | 'email_unverified'
  | 'account_conflict'
  | 'login_failed'
  | 'server_error';

const googleErrorKeyMap: Record<string, OAuthErrorKey> = {
  access_denied: 'access_denied',
  invalid_request: 'invalid_request',
  invalid_state: 'invalid_state',
  google_unavailable: 'unavailable',
  invalid_token: 'invalid_token',
  email_unverified: 'email_unverified',
  account_conflict: 'account_conflict',
  login_failed: 'login_failed',
  server_error: 'server_error',
};

export function googleErrorMessages(t: TFunction): Record<string, string> {
  return Object.fromEntries(
    [
      ['default', t('oauth.error.default', { provider: GOOGLE })],
      ...Object.entries(googleErrorKeyMap).map(([code, key]) => [
      code,
      t(`oauth.error.${key}`, { provider: GOOGLE }),
    ]),
    ],
  );
}

export function googleLoginErrorMessage(code: string | null | undefined): string {
  return oauthLoginErrorMessage(code, googleErrorMessages((key, vars) => translate(getLocale(), key, vars)), GOOGLE);
}

export function GoogleCompletePage() {
  const { completeGoogleLogin } = useAuth();
  const { t } = useI18n();
  return (
    <OAuthCompletePage
      providerName={GOOGLE}
      completeLogin={completeGoogleLogin}
      errorMessages={googleErrorMessages(t)}
    />
  );
}
