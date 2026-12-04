import { describe, expect, it } from 'vitest';
import { genderLabel, normalizeGender, profileDisplayName } from './profileDisplay';

describe('normalizeGender', () => {
  it('keeps male / female and folds everything else into unknown', () => {
    expect(normalizeGender('male')).toBe('male');
    expect(normalizeGender(' Female ')).toBe('female');
    expect(normalizeGender('unknown')).toBe('unknown');
    expect(normalizeGender('other')).toBe('unknown');
    expect(normalizeGender('')).toBe('unknown');
    expect(normalizeGender(undefined)).toBe('unknown');
  });
});

describe('genderLabel', () => {
  it('renders historical other and unset values as 保密', () => {
    expect(genderLabel('male')).toBe('男');
    expect(genderLabel('female')).toBe('女');
    expect(genderLabel('unknown')).toBe('保密');
    expect(genderLabel('other')).toBe('保密');
    expect(genderLabel('')).toBe('保密');
    expect(genderLabel(undefined)).toBe('保密');
  });
});

describe('profileDisplayName', () => {
  it('falls back from display name to name to email handle', () => {
    expect(profileDisplayName({ display_name: 'Alice', name: 'Alice Chen', email: 'alice@example.test' })).toBe('Alice');
    expect(profileDisplayName({ display_name: '', name: 'Alice Chen', email: 'alice@example.test' })).toBe('Alice Chen');
    expect(profileDisplayName({ display_name: '', name: '', email: 'alice@example.test' })).toBe('alice');
  });
});
