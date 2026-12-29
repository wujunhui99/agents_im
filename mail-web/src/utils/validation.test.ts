import { describe, expect, it } from 'vitest';
import { isValidEmail, validateMailboxPrefix } from './validation';

describe('validateMailboxPrefix', () => {
  it('accepts valid prefixes', () => {
    for (const prefix of ['research', 'ops-2026', 'a.b_c', 'abc', 'a'.repeat(32), 'agent1.team']) {
      expect(validateMailboxPrefix(prefix), prefix).toBeNull();
    }
  });

  it('rejects missing and out-of-range lengths', () => {
    expect(validateMailboxPrefix('')).toMatch(/请输入邮箱前缀/);
    expect(validateMailboxPrefix('ab')).toMatch(/3–32/);
    expect(validateMailboxPrefix('a'.repeat(33))).toMatch(/3–32/);
  });

  it('rejects uppercase, whitespace and unsupported characters', () => {
    expect(validateMailboxPrefix('Research')).toMatch(/小写字母/);
    expect(validateMailboxPrefix('hello world')).toMatch(/空格/);
    expect(validateMailboxPrefix('hello+world')).toMatch(/只能包含/);
    expect(validateMailboxPrefix('中文邮箱')).toMatch(/只能包含/);
  });

  it('requires alphanumeric first/last characters and no consecutive dots', () => {
    expect(validateMailboxPrefix('-abc')).toMatch(/开头和结尾/);
    expect(validateMailboxPrefix('abc-')).toMatch(/开头和结尾/);
    expect(validateMailboxPrefix('_abc')).toMatch(/开头和结尾/);
    expect(validateMailboxPrefix('ab..c')).toMatch(/连续的点/);
  });

  it('rejects reserved names', () => {
    for (const prefix of ['admin', 'postmaster', 'no-reply', 'api', 'mcp']) {
      expect(validateMailboxPrefix(prefix), prefix).toMatch(/保留名称/);
    }
  });
});

describe('isValidEmail', () => {
  it('accepts normal addresses and rejects malformed ones', () => {
    expect(isValidEmail('owner@example.com')).toBe(true);
    expect(isValidEmail(' owner@example.co.uk ')).toBe(true);
    expect(isValidEmail('owner@')).toBe(false);
    expect(isValidEmail('owner.example.com')).toBe(false);
    expect(isValidEmail('')).toBe(false);
  });
});
