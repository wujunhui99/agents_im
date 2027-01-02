import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  captureSignupAttribution,
  clearSignupAttribution,
  mailRegisterHref,
  readStoredSignupAttribution,
  SIGNUP_ATTRIBUTION_STORAGE_KEY,
  SIGNUP_ATTRIBUTION_TTL_MS,
  socialAttributionQuery,
} from './signupAttribution';

const NOW = Date.UTC(2027, 0, 1, 12, 0, 0);

describe('mail-web signup attribution capture', () => {
  beforeEach(() => {
    localStorage.clear();
    window.history.replaceState({}, '', '/login');
  });
  afterEach(() => {
    localStorage.clear();
  });

  it('stores sanitized first-touch UTM values from mail.agtim.io', () => {
    const captured = captureSignupAttribution({
      search: '?utm_source=Reddit&utm_medium=Community&utm_campaign=first-users-2027-01',
      referrer: 'https://www.reddit.com/r/selfhosted/comments/abc?token=secret',
      hostname: 'mail.agtim.io',
      now: NOW,
    });
    expect(captured).toMatchObject({
      utmSource: 'reddit',
      utmMedium: 'community',
      utmCampaign: 'first-users-2027-01',
      referrer: 'https://www.reddit.com/r/selfhosted/comments/abc',
      capturedAt: NOW,
    });
    expect(localStorage.getItem(SIGNUP_ATTRIBUTION_STORAGE_KEY)).toContain('reddit');
  });

  it('keeps first-touch values when later visits carry new UTMs', () => {
    captureSignupAttribution({ search: '?utm_source=youtube&utm_campaign=first-users-2027-01', hostname: 'mail.agtim.io', now: NOW });
    const later = captureSignupAttribution({ search: '?utm_source=x&utm_campaign=first-users-2027-01', hostname: 'mail.agtim.io', now: NOW + 1 });
    expect(later?.utmSource).toBe('youtube');
  });

  it('always tags the agtim.io register link with signup_origin=mail.agtim.io', () => {
    window.history.replaceState({}, '', '/login?utm_source=langchain&utm_medium=integration&utm_campaign=first-users-2027-01');
    const href = mailRegisterHref('https://agtim.io');
    const url = new URL(href);
    expect(url.origin + url.pathname).toBe('https://agtim.io/register');
    expect(url.searchParams.get('signup_origin')).toBe('mail.agtim.io');
    expect(url.searchParams.get('utm_source')).toBe('langchain');
    expect(url.searchParams.get('utm_medium')).toBe('integration');
    expect(url.searchParams.get('utm_campaign')).toBe('first-users-2027-01');
  });

  it('builds a register link without UTMs when there was no campaign touch', () => {
    window.history.replaceState({}, '', '/login');
    const href = mailRegisterHref('https://agtim.io/');
    expect(href).toBe('https://agtim.io/register?signup_origin=mail.agtim.io');
  });

  it('expires and clears stored attribution', () => {
    captureSignupAttribution({ search: '?utm_source=x', hostname: 'mail.agtim.io', now: NOW });
    expect(readStoredSignupAttribution(NOW + SIGNUP_ATTRIBUTION_TTL_MS + 1)).toBeNull();
    captureSignupAttribution({ search: '?utm_source=x', hostname: 'mail.agtim.io', now: NOW });
    clearSignupAttribution();
    expect(readStoredSignupAttribution(NOW)).toBeNull();
  });

  it('forwards first-touch values to social login start', () => {
    captureSignupAttribution({ search: '?utm_source=dify&utm_medium=integration&utm_campaign=first-users-2027-01', hostname: 'mail.agtim.io', now: NOW });
    expect(socialAttributionQuery()).toEqual({
      utm_source: 'dify',
      utm_medium: 'integration',
      utm_campaign: 'first-users-2027-01',
    });
  });
});
