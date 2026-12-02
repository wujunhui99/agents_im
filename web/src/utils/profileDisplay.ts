import type { UserProfile } from '../api/user';

export const UNKNOWN_CONTACT_LABEL = '未知联系人';
export const UNKNOWN_ACCOUNT_TYPE_LABEL = '账号类型未同步';

// emailHandle 取邮箱本地部分（@ 之前）作为展示用 handle；没有 @ 时原样返回。
export function emailHandle(email?: string) {
  const value = email?.trim() ?? '';
  if (!value) {
    return '';
  }
  const at = value.indexOf('@');
  return at > 0 ? value.slice(0, at) : value;
}

export function profileDisplayName(profile: Pick<UserProfile, 'display_name' | 'name' | 'email'>) {
  return firstNonEmpty(profile.display_name, profile.name, emailHandle(profile.email)) ?? UNKNOWN_CONTACT_LABEL;
}

// profileHandle 是联系人/会话列表里展示的轻量账号标识（email 本地部分），不暴露完整邮箱。
export function profileHandle(profile: Pick<UserProfile, 'email'>) {
  return firstNonEmpty(emailHandle(profile.email));
}

export function accountTypeLabel(accountType?: UserProfile['account_type']) {
  if (accountType === 'agent') {
    return 'Agent';
  }
  if (accountType === 'admin') {
    return '管理员';
  }
  if (accountType === 'user') {
    return '用户';
  }
  return UNKNOWN_ACCOUNT_TYPE_LABEL;
}

export function genderLabel(gender?: string) {
  switch (gender) {
    case 'male':
      return '男';
    case 'female':
      return '女';
    case 'other':
      return '其他';
    case 'unknown':
    case '':
    case undefined:
      return '未设置';
    default:
      return gender;
  }
}

export function avatarText(value: string, fallback = UNKNOWN_CONTACT_LABEL) {
  return (value.trim() || fallback).slice(0, 2).toUpperCase();
}

export function firstNonEmpty(...values: Array<string | undefined | null>) {
  return values.map((value) => value?.trim()).find((value): value is string => Boolean(value));
}
