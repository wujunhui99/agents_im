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
