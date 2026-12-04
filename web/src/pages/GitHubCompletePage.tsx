import { useAuth } from '../auth/AuthContext';
import { OAuthCompletePage, oauthLoginErrorMessage } from './OAuthCompletePage';

const githubErrorMessages: Record<string, string> = {
  access_denied: '已取消 GitHub 授权',
  invalid_request: '登录请求不完整，请重新使用 GitHub 登录',
  invalid_state: '登录状态已过期或被重复使用，请重新登录',
  github_unavailable: 'GitHub 登录暂时不可用，请稍后重试',
  invalid_token: 'GitHub 返回的账号信息无效，请重试',
  email_unverified: '该 GitHub 账号没有已验证的主邮箱，无法用于登录',
  account_conflict: '该邮箱已绑定其他 GitHub 账号，请使用密码登录或联系管理员',
  login_failed: '登录失败，请稍后重试',
  server_error: '服务暂时不可用，请稍后重试',
};

export function githubLoginErrorMessage(code: string | null | undefined): string {
  return oauthLoginErrorMessage(code, githubErrorMessages, 'GitHub');
}

export function GitHubCompletePage() {
  const { completeGitHubLogin } = useAuth();
  return (
    <OAuthCompletePage
      providerName="GitHub"
      completeLogin={completeGitHubLogin}
      errorMessages={githubErrorMessages}
    />
  );
}
