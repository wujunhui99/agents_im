import { useAuth } from '../auth/AuthContext';
import { getLocale, translate, useI18n, type TFunction } from '../i18n';
import { OAuthCompletePage, oauthLoginErrorMessage } from './OAuthCompletePage';

const GITHUB = 'GitHub';

type OAuthErrorKey =
  | 'access_denied'
  | 'invalid_request'
  | 'invalid_state'
  | 'unavailable'
  | 'invalid_token'
  | 'github_email_unverified'
  | 'account_conflict'
  | 'login_failed'
  | 'server_error';

const githubErrorKeyMap: Record<string, OAuthErrorKey> = {
  access_denied: 'access_denied',
  invalid_request: 'invalid_request',
  invalid_state: 'invalid_state',
  github_unavailable: 'unavailable',
  invalid_token: 'invalid_token',
  email_unverified: 'github_email_unverified',
  account_conflict: 'account_conflict',
  login_failed: 'login_failed',
  server_error: 'server_error',
};

export function githubErrorMessages(t: TFunction): Record<string, string> {
  return Object.fromEntries(
    [
      ['default', t('oauth.error.default', { provider: GITHUB })],
      ...Object.entries(githubErrorKeyMap).map(([code, key]) => [
      code,
      t(`oauth.error.${key}`, { provider: GITHUB }),
    ]),
    ],
  );
}

export function githubLoginErrorMessage(code: string | null | undefined): string {
  return oauthLoginErrorMessage(code, githubErrorMessages((key, vars) => translate(getLocale(), key, vars)), GITHUB);
}

export function GitHubCompletePage() {
  const { completeGitHubLogin } = useAuth();
  const { t } = useI18n();
  return (
    <OAuthCompletePage
      providerName={GITHUB}
      completeLogin={completeGitHubLogin}
      errorMessages={githubErrorMessages(t)}
    />
  );
}
