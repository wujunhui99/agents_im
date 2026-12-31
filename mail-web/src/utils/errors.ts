import { ApiError } from '../api/client';

export type AuthErrorContext =
  | 'code'
  | 'requestLoginCode'
  | 'oauth';

export function asApiError(error: unknown): ApiError {
  if (error instanceof ApiError) {
    return error;
  }
  if (error instanceof Error) {
    return new ApiError({ code: 'UNKNOWN', message: error.message, status: 0 });
  }
  return new ApiError({ code: 'UNKNOWN', message: '操作失败，请稍后重试。', status: 0 });
}

const CREDENTIAL_CODES = new Set([
  'UNAUTHENTICATED',
  'UNAUTHORIZED',
  'INVALID_CREDENTIALS',
  'INVALID_PASSWORD',
  'INVALID_CODE',
  'CODE_INVALID',
  'CODE_EXPIRED',
  'EMAIL_CODE_INVALID',
  'VERIFICATION_CODE_INVALID',
  'LOGIN_FAILED',
]);

export function describeAuthError(error: unknown, context: AuthErrorContext): string {
  const api = asApiError(error);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return '网络连接失败，请检查网络后重试。';
  }
  if (code === 'TOO_MANY_REQUESTS' || code === 'RATE_LIMITED' || api.status === 429) {
    return '操作过于频繁，请稍后再试。';
  }
  if (context === 'code') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return '验证码不正确或已过期，请重新获取。';
    }
  } else if (context === 'oauth') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return '登录凭证无效或已过期，请重新登录。';
    }
  }
  if (code === 'ALREADY_EXISTS' || code === 'USER_EXISTS' || code === 'EMAIL_EXISTS') {
    return '该邮箱已注册，请直接登录。';
  }
  if (code === 'INVALID_ARGUMENT') {
    if (context === 'code') {
      return '验证码不正确或已过期，请重新获取。';
    }
    return '提交的信息有误，请检查后重试。';
  }
  return api.message?.trim() || '操作失败，请稍后重试。';
}

export function describeClaimError(error: unknown): string {
  const api = asApiError(error);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return '网络连接失败，请检查网络后重试。';
  }
  if (code === 'QUOTA_EXCEEDED') {
    return '邮箱额度不足或该免费额度已用完。每个免费账号最多 3 个免费邮箱，每个 Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个；@agtim.io 及额外邮箱需要购买容量。请前往 Billing 购买更多额度。';
  }
  if (code === 'ALREADY_EXISTS') {
    return '这个邮箱前缀已被占用，请换一个前缀试试。';
  }
  if (code === 'INVALID_ARGUMENT') {
    if (api.message?.toLowerCase().includes('prefix is reserved')) {
      return '这个前缀是系统保留名称，请换一个。';
    }
    return '邮箱前缀不符合规则，请检查后重试。';
  }
  return api.message?.trim() || '领取失败，请稍后重试。';
}

export function describeOrderError(error: unknown): string {
  const api = asApiError(error);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return '网络连接失败，请检查网络后重试。';
  }
  if (code === 'INVALID_ARGUMENT') {
    return '购买信息无效，请检查购买数量和支付渠道后重试。';
  }
  if (code === 'QUOTA_EXCEEDED') {
    return '当前额度状态不允许购买，请刷新页面后重试。';
  }
  return api.message?.trim() || '创建订单失败，请稍后重试。';
}

export function describeGenericError(error: unknown, fallback = '操作失败，请稍后重试。'): string {
  const api = asApiError(error);
  if (api.code.toUpperCase() === 'NETWORK_ERROR') {
    return '网络连接失败，请检查网络后重试。';
  }
  return api.message?.trim() || fallback;
}
