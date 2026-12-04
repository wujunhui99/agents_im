import { describe, expect, it } from 'vitest';
import {
  ISO_REGION_CODES,
  filterRegionOptions,
  normalizeRegionValue,
  regionDisplayName,
  regionOptions,
} from './regionOptions';

describe('ISO region codes', () => {
  it('covers the full ISO 3166-1 alpha-2 set including Antarctica', () => {
    expect(ISO_REGION_CODES).toHaveLength(249);
    expect(new Set(ISO_REGION_CODES).size).toBe(249);
    expect(ISO_REGION_CODES).toContain('AQ');
    for (const code of ['CN', 'US', 'JP', 'GB', 'DE', 'HK', 'TW']) {
      expect(ISO_REGION_CODES).toContain(code);
    }
  });

  it('localizes display names with Intl.DisplayNames', () => {
    expect(regionDisplayName('AQ', 'zh-CN')).toBe('南极洲');
    expect(regionDisplayName('CN', 'zh-CN')).toBe('中国');
    expect(regionDisplayName('US', 'zh-CN')).toBe('美国');
    expect(regionDisplayName('JP', 'zh-CN')).toBe('日本');
    expect(regionDisplayName('CN', 'en-US')).toBe('China');
    expect(regionDisplayName('US', 'en-US')).toBe('United States');
    expect(regionDisplayName('JP', 'en-US')).toBe('Japan');
    expect(regionDisplayName('AQ', 'en-US')).toBe('Antarctica');
  });

  it('normalizes known codes and keeps historical free text', () => {
    expect(normalizeRegionValue('cn')).toBe('CN');
    expect(normalizeRegionValue(' aq ')).toBe('AQ');
    expect(normalizeRegionValue('Shanghai')).toBe('Shanghai');
    expect(normalizeRegionValue('中国')).toBe('中国');
    expect(normalizeRegionValue('UK')).toBe('UK');
    expect(normalizeRegionValue('')).toBe('');
    expect(regionDisplayName('Shanghai', 'zh-CN')).toBe('Shanghai');
  });

  it('searches by code, Chinese name and English name', () => {
    const options = regionOptions('zh-CN');
    expect(filterRegionOptions(options, 'AQ').some((option) => option.code === 'AQ')).toBe(true);
    expect(filterRegionOptions(options, '南极').some((option) => option.code === 'AQ')).toBe(true);
    expect(filterRegionOptions(options, 'Antarctica').some((option) => option.code === 'AQ')).toBe(true);
    expect(filterRegionOptions(options, 'CN').some((option) => option.code === 'CN')).toBe(true);
    expect(filterRegionOptions(options, '中国').some((option) => option.code === 'CN')).toBe(true);
    expect(filterRegionOptions(options, 'China').some((option) => option.code === 'CN')).toBe(true);
    expect(filterRegionOptions(options, 'JP').some((option) => option.code === 'JP')).toBe(true);
    expect(filterRegionOptions(options, '日本').some((option) => option.code === 'JP')).toBe(true);
    expect(filterRegionOptions(options, 'Japan').some((option) => option.code === 'JP')).toBe(true);
  });

  it('returns no options for an unmatched query', () => {
    expect(filterRegionOptions(regionOptions('zh-CN'), 'zzzz-no-such-region')).toEqual([]);
  });

  it('builds the option list once per locale', () => {
    expect(regionOptions('zh-CN')).toBe(regionOptions('zh-CN'));
    expect(regionOptions('zh-CN')).not.toBe(regionOptions('en-US'));
  });
});
