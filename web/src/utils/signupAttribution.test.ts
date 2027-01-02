import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  captureSignupAttribution,
  clearSignupAttribution,
  readStoredSignupAttribution,
  SIGNUP_ATTRIBUTION_TTL_MS,
  signupAttributionPayload,
  socialAttributionQuery,
} from './signupAttribution';

const NOW = Date.UTC(2027, 0, 1, 12, 0, 0);

describe('web signup attribution capture', () => {
  beforeEach(() => {
    localStorage.clear();
    window.history.replaceState({}, '', '/login');
  });
  afterEach(() => {
    localStorage.clear();
  });

  it('captures sanitized first-touch UTM values and an external referrer', () => {
    const captured = captureSignupAttribution({
      search: '?utm_source=Hacker%20News&utm_medium=launch&utm_campaign=first-users-2027-01&utm_content=show-hn&utm_term=agent%20email',
      referrer: 'https://news.ycombinator.com/item?id=1&token=secret#frag',
      hostname: 'agtim.io',
      now: NOW,
    });
    expect(captured).toMatchObject({
      utmSource: 'hacker-news',
      utmMedium: 'launch',
      utmCampaign: 'first-users-2027-01',
      utmContent: 'show-hn',
      utmTerm: 'agent-email',
      referrer: 'https://news.ycombinator.com/item',
      capturedAt: NOW,
    });
    expect(captured?.referrer).not.toContain('token');
  });

  it('keeps the first touch when a later visit carries different UTM values', () => {
    captureSignupAttribution({
      search: '?utm_source=hackernews&utm_medium=launch&utm_campaign=first-users-2027-01',
      hostname: 'agtim.io',
      now: NOW,
    });
    const later = captureSignupAttribution({
      search: '?utm_source=youtube&utm_medium=launch&utm_campaign=first-users-2027-01',
      hostname: 'agtim.io',
      now: NOW + 1000,
    });
    expect(later?.utmSource).toBe('hackernews');
  });

  it('lets an explicit signup_origin name the product the signup came from', () => {
    captureSignupAttribution({
      search: '?utm_source=hackernews&utm_medium=launch&utm_campaign=first-users-2027-01',
      hostname: 'agtim.io',
      now: NOW,
    });
    const atSignup = captureSignupAttribution({
      search: '?signup_origin=mail.agtim.io&utm_source=youtube',
      hostname: 'agtim.io',
      now: NOW + 1000,
    });
    expect(atSignup?.signupOrigin).toBe('mail.agtim.io');
    expect(atSignup?.utmSource).toBe('hackernews');
  });

  it('does not store a record without a meaningful touch', () => {
    expect(
      captureSignupAttribution({
        search: '',
        referrer: '',
        hostname: 'agtim.io',
        now: NOW,
      }),
    ).toBeNull();
    expect(localStorage.length).toBe(0);
  });

  it('ignores same-host referrers and unsafe UTM characters', () => {
    const captured = captureSignupAttribution({
      search: '?utm_source=%3Cscript%3Ealert(1)%3C/script%3E&utm_campaign=first-users-2027-01',
      referrer: 'https://agtim.io/login',
      hostname: 'agtim.io',
      now: NOW,
    });
    expect(captured?.referrer).toBeUndefined();
    expect(captured?.utmSource).toBe('script-alert-1-script');
    expect(captured?.utmCampaign).toBe('first-users-2027-01');
  });

  it('expires stored attribution after 30 days', () => {
    captureSignupAttribution({
      search: '?utm_source=reddit&utm_medium=community',
      hostname: 'agtim.io',
      now: NOW,
    });
    expect(readStoredSignupAttribution(NOW + SIGNUP_ATTRIBUTION_TTL_MS + 1)).toBeNull();
  });

  it('builds the registration payload with an explicit origin on product hosts', () => {
    window.history.replaceState({}, '', '/register?utm_source=producthunt&utm_medium=launch&utm_campaign=first-users-2027-01&signup_origin=agtim.io');
    const payload = signupAttributionPayload();
    expect(payload).toEqual({
      signup_origin: 'agtim.io',
      utm_source: 'producthunt',
      utm_medium: 'launch',
      utm_campaign: 'first-users-2027-01',
    });
    expect(socialAttributionQuery()).toEqual({
      utm_source: 'producthunt',
      utm_medium: 'launch',
      utm_campaign: 'first-users-2027-01',
    });
  });

  it('omits origin on unknown hosts so the server does not guess', () => {
    window.history.replaceState({}, '', '/register');
    expect(signupAttributionPayload()).toEqual({});
  });

  it('clears attribution after a successful signup', () => {
    captureSignupAttribution({ search: '?utm_source=x', hostname: 'agtim.io', now: NOW });
    clearSignupAttribution();
    expect(readStoredSignupAttribution(NOW)).toBeNull();
  });
});
