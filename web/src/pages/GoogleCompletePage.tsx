import { useAuth } from '../auth/AuthContext';
import { OAuthCompletePage, oauthLoginErrorMessage } from './OAuthCompletePage';

const googleErrorMessages: Record<string, string> = {
  access_denied: '已取消 Google 授权',
  invalid_request: '登录请求不完整，请重新使用 Google 登录',
  invalid_state: '登录状态已过期或被重复使用，请重新登录',
  google_unavailable: 'Google 登录暂时不可用，请稍后重试',
  invalid_token: 'Google 返回的凭证无效，请重试',
  email_unverified: '该 Google 邮箱未经验证，无法用于登录',
  account_conflict: '该邮箱已绑定其他 Google 账号，请使用密码登录或联系管理员',
  login_failed: '登录失败，请稍后重试',
  server_error: '服务暂时不可用，请稍后重试',
};

export function googleLoginErrorMessage(code: string | null | undefined): string {
  return oauthLoginErrorMessage(code, googleErrorMessages, 'Google');
}

export function GoogleCompletePage() {
  const { completeGoogleLogin } = useAuth();
  return (
    <OAuthCompletePage
      providerName="Google"
      completeLogin={completeGoogleLogin}
      errorMessages={googleErrorMessages}
    />
  );
}
