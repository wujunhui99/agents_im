import { getLocale, translate } from '../i18n';
import type { UserProfile } from '../api/user';

export const UNKNOWN_CONTACT_LABEL = translate(getLocale(), 'common.contact.unknown');

export type ProfileGender = 'male' | 'female' | 'unknown';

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

/**
 * 性别只在 male / female / unknown 三态里展示。
 * 空值和历史 `other` 都归一到 `unknown`（界面显示「保密」），不再出现「其他」。
 */
export function normalizeGender(gender?: string): ProfileGender {
  switch (gender?.trim().toLowerCase()) {
    case 'male':
      return 'male';
    case 'female':
      return 'female';
    default:
      return 'unknown';
  }
}

export function genderLabel(gender?: string) {
  switch (normalizeGender(gender)) {
    case 'male':
      return '男';
    case 'female':
      return '女';
    default:
      return '保密';
  }
}

export function avatarText(value: string, fallback = UNKNOWN_CONTACT_LABEL) {
  return (value.trim() || fallback).slice(0, 2).toUpperCase();
}

export function firstNonEmpty(...values: Array<string | undefined | null>) {
  return values.map((value) => value?.trim()).find((value): value is string => Boolean(value));
}
