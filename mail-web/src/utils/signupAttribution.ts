// First-touch signup attribution capture for mail.agtim.io.
//
// Agent Mail has no separate registration form: its "create account" link opens
// agtim.io/register. This module remembers the first UTM touch on mail.agtim.io
// and builds that link with signup_origin=mail.agtim.io so the main web signup
// records where the account came from. No PII is stored.

export type SignupAttribution = {
  signupOrigin?: string;
  utmSource?: string;
  utmMedium?: string;
  utmCampaign?: string;
  utmContent?: string;
  utmTerm?: string;
  referrer?: string;
  capturedAt: number;
};

export type SignupAttributionQuery = {
  utm_source?: string;
  utm_medium?: string;
  utm_campaign?: string;
  utm_content?: string;
  utm_term?: string;
  referrer?: string;
};

export type CaptureOptions = {
  search?: string;
  referrer?: string;
  hostname?: string;
  now?: number;
};

export const SIGNUP_ATTRIBUTION_STORAGE_KEY = 'agents_im_signup_attribution_v1';
export const SIGNUP_ATTRIBUTION_TTL_MS = 30 * 24 * 60 * 60 * 1000;
const MAX_TOKEN_LENGTH = 64;
const MAX_REFERRER_LENGTH = 255;

export function normalizeOrigin(raw: string | null | undefined): string {
  const value = (raw ?? '').trim().toLowerCase();
  if (!value) {
    return '';
  }
  let host = value.replace(/\/+$/, '');
  if (value.includes('://')) {
    try {
      host = new URL(value).hostname.toLowerCase();
    } catch {
      return '';
    }
  }
  if (host === 'agtim.io' || host === 'www.agtim.io') {
    return 'agtim.io';
  }
  if (host === 'mail.agtim.io') {
    return 'mail.agtim.io';
  }
  return '';
}

export function normalizeToken(raw: string | null | undefined): string {
  const value = (raw ?? '').trim().toLowerCase();
  let out = '';
  let lastDash = false;
  for (const ch of value) {
    if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
      out += ch;
      lastDash = false;
    } else if (ch === '-') {
      if (!lastDash) {
        out += ch;
      }
      lastDash = true;
    } else if (ch === '.' || ch === '_') {
      out += ch;
      lastDash = false;
    } else if (!lastDash) {
      out += '-';
      lastDash = true;
    }
  }
  out = out.replace(/^[-._]+|[-._]+$/g, '');
  if (out.length > MAX_TOKEN_LENGTH) {
    out = out.slice(0, MAX_TOKEN_LENGTH).replace(/[-._]+$/g, '');
  }
  return out;
}

export function sanitizeReferrer(raw: string | null | undefined): string {
  const value = (raw ?? '').trim();
  if (!value) {
    return '';
  }
  try {
    const parsed = new URL(value);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return '';
    }
    const path = parsed.pathname === '/' ? '' : parsed.pathname;
    const out = `${parsed.protocol.toLowerCase()}//${parsed.host.toLowerCase()}${path}`;
    return out.length > MAX_REFERRER_LENGTH ? out.slice(0, MAX_REFERRER_LENGTH) : out;
  } catch {
    return '';
  }
}

function hasUtm(attr: SignupAttribution): boolean {
  return Boolean(attr.utmSource || attr.utmMedium || attr.utmCampaign || attr.utmContent || attr.utmTerm);
}

function storage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function readStoredSignupAttribution(now = Date.now()): SignupAttribution | null {
  const store = storage();
  if (!store) {
    return null;
  }
  try {
    const raw = store.getItem(SIGNUP_ATTRIBUTION_STORAGE_KEY);
    if (!raw) {
      return null;
    }
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object') {
      store.removeItem(SIGNUP_ATTRIBUTION_STORAGE_KEY);
      return null;
    }
    const capturedAt = Number(parsed.capturedAt);
    if (!Number.isFinite(capturedAt) || now - capturedAt > SIGNUP_ATTRIBUTION_TTL_MS || capturedAt > now + 60_000) {
      store.removeItem(SIGNUP_ATTRIBUTION_STORAGE_KEY);
      return null;
    }
    return {
      signupOrigin: normalizeOrigin(String(parsed.signupOrigin ?? '')) || undefined,
      utmSource: normalizeToken(String(parsed.utmSource ?? '')) || undefined,
      utmMedium: normalizeToken(String(parsed.utmMedium ?? '')) || undefined,
      utmCampaign: normalizeToken(String(parsed.utmCampaign ?? '')) || undefined,
      utmContent: normalizeToken(String(parsed.utmContent ?? '')) || undefined,
      utmTerm: normalizeToken(String(parsed.utmTerm ?? '')) || undefined,
      referrer: sanitizeReferrer(String(parsed.referrer ?? '')) || undefined,
      capturedAt,
    };
  } catch {
    try {
      store.removeItem(SIGNUP_ATTRIBUTION_STORAGE_KEY);
    } catch {
      /* ignore unavailable storage */
    }
    return null;
  }
}

function writeStoredSignupAttribution(attr: SignupAttribution): void {
  try {
    storage()?.setItem(SIGNUP_ATTRIBUTION_STORAGE_KEY, JSON.stringify(attr));
  } catch {
    /* storage may be unavailable; capture is best effort client-side */
  }
}

export function clearSignupAttribution(): void {
  try {
    storage()?.removeItem(SIGNUP_ATTRIBUTION_STORAGE_KEY);
  } catch {
    /* ignore unavailable storage */
  }
}

function defaultOptions(): Required<Omit<CaptureOptions, 'now'>> & { now: number } {
  return {
    search: typeof window === 'undefined' ? '' : window.location.search,
    referrer: typeof document === 'undefined' ? '' : document.referrer,
    hostname: typeof window === 'undefined' ? '' : window.location.hostname,
    now: Date.now(),
  };
}

export function captureSignupAttribution(options: CaptureOptions = {}): SignupAttribution | null {
  const defaults = defaultOptions();
  const search = options.search ?? defaults.search;
  const referrer = options.referrer ?? defaults.referrer;
  const hostname = options.hostname ?? defaults.hostname;
  const now = options.now ?? defaults.now;
  const params = new URLSearchParams(search);
  const query: Pick<SignupAttribution, 'utmSource' | 'utmMedium' | 'utmCampaign' | 'utmContent' | 'utmTerm'> = {
    utmSource: normalizeToken(params.get('utm_source')) || undefined,
    utmMedium: normalizeToken(params.get('utm_medium')) || undefined,
    utmCampaign: normalizeToken(params.get('utm_campaign')) || undefined,
    utmContent: normalizeToken(params.get('utm_content')) || undefined,
    utmTerm: normalizeToken(params.get('utm_term')) || undefined,
  };
  const queryHasUtm = Object.values(query).some(Boolean);
  const queryOrigin = normalizeOrigin(params.get('signup_origin'));
  const cleanedReferrer = sanitizeReferrer(referrer);
  let externalReferrer = '';
  if (cleanedReferrer) {
    try {
      const host = new URL(cleanedReferrer).hostname.toLowerCase();
      if (host && host !== hostname.toLowerCase()) {
        externalReferrer = cleanedReferrer;
      }
    } catch {
      externalReferrer = '';
    }
  }

  const stored = readStoredSignupAttribution(now);
  if (stored) {
    const firstTouchRecorded = hasUtm(stored) || Boolean(stored.referrer);
    const next: SignupAttribution = { ...stored };
    if (!firstTouchRecorded && queryHasUtm) {
      Object.assign(next, query);
    }
    if (!firstTouchRecorded && externalReferrer) {
      next.referrer = externalReferrer;
    }
    if (queryOrigin) {
      next.signupOrigin = queryOrigin;
    }
    if (JSON.stringify(next) !== JSON.stringify(stored)) {
      writeStoredSignupAttribution(next);
    }
    return next;
  }

  if (!queryHasUtm && !queryOrigin && !externalReferrer) {
    return null;
  }
  const fresh: SignupAttribution = {
    ...(queryOrigin ? { signupOrigin: queryOrigin } : {}),
    ...(queryHasUtm ? query : {}),
    ...(externalReferrer ? { referrer: externalReferrer } : {}),
    capturedAt: now,
  };
  writeStoredSignupAttribution(fresh);
  return fresh;
}

// mailRegisterHref builds the agtim.io registration link. It always carries
// signup_origin=mail.agtim.io plus any first-touch UTM values captured here.
export function mailRegisterHref(baseOrigin: string): string {
  const stored = captureSignupAttribution();
  const params = new URLSearchParams();
  params.set('signup_origin', 'mail.agtim.io');
  if (stored?.utmSource) params.set('utm_source', stored.utmSource);
  if (stored?.utmMedium) params.set('utm_medium', stored.utmMedium);
  if (stored?.utmCampaign) params.set('utm_campaign', stored.utmCampaign);
  if (stored?.utmContent) params.set('utm_content', stored.utmContent);
  if (stored?.utmTerm) params.set('utm_term', stored.utmTerm);
  const base = baseOrigin.replace(/\/+$/, '');
  return `${base}/register?${params.toString()}`;
}

// socialAttributionQuery forwards first-touch UTM/referrer to the social login
// start endpoint. The signup origin is derived server-side from return_to.
export function socialAttributionQuery(): SignupAttributionQuery {
  const stored = captureSignupAttribution();
  const query: SignupAttributionQuery = {};
  if (stored?.utmSource) query.utm_source = stored.utmSource;
  if (stored?.utmMedium) query.utm_medium = stored.utmMedium;
  if (stored?.utmCampaign) query.utm_campaign = stored.utmCampaign;
  if (stored?.utmContent) query.utm_content = stored.utmContent;
  if (stored?.utmTerm) query.utm_term = stored.utmTerm;
  if (stored?.referrer) query.referrer = stored.referrer;
  return query;
}
