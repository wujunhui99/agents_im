type NavigatorHints = {
  userAgent?: string;
  platform?: string;
  maxTouchPoints?: number;
  userAgentData?: { platform?: string; mobile?: boolean };
};

/**
 * Human-readable name for a newly registered passkey.
 *
 * This is intentionally a best-effort label derived from the browser's public
 * platform hints. WebAuthn does not expose the authenticator model, and a
 * cross-device passkey may actually live on a phone even when registration was
 * started on a laptop, so the name stays short and remains editable.
 */
export function detectPasskeyDeviceName(hints: NavigatorHints = globalThis.navigator ?? {}): string {
  const ua = hints.userAgent ?? '';
  const platformHint = hints.userAgentData?.platform ?? hints.platform ?? '';
  const touchPoints = hints.maxTouchPoints ?? 0;

  const os = detectOs(ua, platformHint, touchPoints);
  const browser = detectBrowser(ua);
  return [os, browser].filter(Boolean).join(' · ') || 'Passkey';
}

const DEVICE_ID_KEY = 'agents-im.passkey.deviceId.v1';

type StorageLike = Pick<Storage, 'getItem' | 'setItem'>;

/**
 * Stable, random per-browser suffix. It is not a hardware fingerprint and never
 * leaves the browser except as part of the editable passkey name.
 */
export function getPasskeyDeviceSuffix(storage?: StorageLike | null): string {
  const target = storage ?? safeLocalStorage();
  try {
    const existing = target?.getItem(DEVICE_ID_KEY);
    if (existing && /^[0-9a-f]{8}$/i.test(existing)) {
      return existing.slice(0, 4).toUpperCase();
    }
    const bytes = new Uint8Array(4);
    crypto.getRandomValues(bytes);
    const id = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
    target?.setItem(DEVICE_ID_KEY, id);
    return id.slice(0, 4).toUpperCase();
  } catch {
    return '????';
  }
}

/** Suggested name for a new passkey, e.g. `macOS · Chrome · 7F3A`. */
export function buildPasskeyName(hints?: NavigatorHints, storage?: StorageLike | null): string {
  return `${detectPasskeyDeviceName(hints)} · ${getPasskeyDeviceSuffix(storage)}`;
}

function safeLocalStorage(): StorageLike | null {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

function detectOs(ua: string, platformHint: string, touchPoints: number): string {
  if (/iPhone|iPod/i.test(ua)) {
    return 'iPhone';
  }
  // iPadOS 13+ can identify as Macintosh; touch points distinguish it.
  if (/iPad/i.test(ua) || (/Mac/i.test(platformHint) && touchPoints > 1)) {
    return 'iPad';
  }
  if (/Android/i.test(ua)) {
    return 'Android';
  }
  if (/Windows/i.test(ua) || /Win/i.test(platformHint)) {
    return 'Windows';
  }
  if (/CrOS/i.test(ua)) {
    return 'ChromeOS';
  }
  if (/Mac OS X|Macintosh/i.test(ua) || /mac/i.test(platformHint)) {
    return 'macOS';
  }
  if (/Linux/i.test(ua) || /Linux/i.test(platformHint)) {
    return 'Linux';
  }
  return '';
}

function detectBrowser(ua: string): string {
  if (/Edg\//i.test(ua)) {
    return 'Edge';
  }
  if (/OPR\/|Opera/i.test(ua)) {
    return 'Opera';
  }
  if (/Firefox\/|FxiOS/i.test(ua)) {
    return 'Firefox';
  }
  if (/CriOS/i.test(ua)) {
    return 'Chrome';
  }
  if (/Chrome\//i.test(ua)) {
    return 'Chrome';
  }
  if (/Safari\//i.test(ua)) {
    return 'Safari';
  }
  return '';
}
