import { ApiError } from '../api/client';

export type AuthErrorContext =
  | 'password'
  | 'code'
  | 'requestLoginCode'
  | 'register'
  | 'registerCode';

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
  if (context === 'password') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return '邮箱或密码不正确，请检查后重试。';
    }
  } else if (context === 'code') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return '验证码不正确或已过期，请重新获取。';
    }
  }
  if (code === 'ALREADY_EXISTS' || code === 'USER_EXISTS' || code === 'EMAIL_EXISTS') {
    return '该邮箱已注册，请直接登录。';
  }
  if (code === 'INVALID_ARGUMENT') {
    if (context === 'code') {
      return '验证码不正确或已过期，请重新获取。';
    }
    if (context === 'password') {
      return '登录信息不完整或格式有误，请检查邮箱和密码。';
    }
    if (context === 'register') {
      return '注册信息有误，请检查邮箱、验证码和密码。';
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
    return '邮箱额度不足或该后缀需要购买额度。每个 Agent 在 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 各可免费领取 1 个邮箱；@agtim.io 及同后缀额外邮箱需要购买容量。请前往 Billing 购买更多额度。';
  }
  if (code === 'ALREADY_EXISTS') {
    return '这个邮箱前缀已被占用，请换一个前缀试试。';
  }
  if (code === 'INVALID_ARGUMENT') {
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
