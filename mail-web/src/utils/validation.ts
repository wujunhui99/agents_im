export const MAIL_DOMAIN = 'agtim.io';

export const RESERVED_MAILBOX_PREFIXES: ReadonlySet<string> = new Set([
  'postmaster',
  'hostmaster',
  'webmaster',
  'admin',
  'administrator',
  'root',
  'abuse',
  'security',
  'mailer-daemon',
  'noreply',
  'no-reply',
  'support',
  'billing',
  'api',
  'www',
  'mail',
  'smtp',
  'imap',
  'pop',
  'pop3',
  'system',
  'mcp',
  'agent',
  'agents',
  'privacy',
  'legal',
]);

/**
 * Client-side mirror of the mailbox prefix rules. Returns a Chinese error
 * message, or null when the prefix is acceptable. The backend remains the
 * source of truth (ALREADY_EXISTS / INVALID_ARGUMENT).
 */
export function validateMailboxPrefix(prefix: string): string | null {
  if (!prefix) {
    return '请输入邮箱前缀。';
  }
  if (/\s/.test(prefix)) {
    return '邮箱前缀不能包含空格。';
  }
  if (prefix.length < 3 || prefix.length > 32) {
    return '邮箱前缀长度需为 3–32 个字符。';
  }
  if (/[A-Z]/.test(prefix)) {
    return '邮箱前缀只能使用小写字母。';
  }
  if (!/^[a-z0-9._-]+$/.test(prefix)) {
    return '邮箱前缀只能包含小写字母、数字、点（.）、下划线（_）和连字符（-）。';
  }
  if (!/^[a-z0-9]/.test(prefix) || !/[a-z0-9]$/.test(prefix)) {
    return '邮箱前缀必须以字母或数字开头和结尾。';
  }
  if (prefix.includes('..')) {
    return '邮箱前缀不能包含连续的点（..）。';
  }
  if (RESERVED_MAILBOX_PREFIXES.has(prefix)) {
    return '这个前缀是系统保留名称，请换一个。';
  }
  return null;
}

export function isValidEmail(email: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim());
}
