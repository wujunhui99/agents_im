import { describe, expect, it } from 'vitest';
import { buildPasskeyName, detectPasskeyDeviceName, getPasskeyDeviceSuffix } from './deviceName';

describe('detectPasskeyDeviceName', () => {
  it('labels a macOS Chrome passkey', () => {
    expect(
      detectPasskeyDeviceName({
        userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36',
        platform: 'MacIntel',
      }),
    ).toBe('macOS · Chrome');
  });

  it('labels an iPhone Safari passkey', () => {
    expect(
      detectPasskeyDeviceName({
        userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1',
        platform: 'iPhone',
      }),
    ).toBe('iPhone · Safari');
  });

  it('detects iPadOS desktop-mode user agents', () => {
    expect(
      detectPasskeyDeviceName({
        userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15',
        platform: 'MacIntel',
        maxTouchPoints: 5,
      }),
    ).toBe('iPad · Safari');
  });

  it('labels Windows Edge and Android Chrome', () => {
    expect(
      detectPasskeyDeviceName({
        userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0',
        platform: 'Win32',
      }),
    ).toBe('Windows · Edge');
    expect(
      detectPasskeyDeviceName({
        userAgent: 'Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/140.0.0.0 Mobile Safari/537.36',
        platform: 'Linux armv8l',
      }),
    ).toBe('Android · Chrome');
  });

  it('falls back to Passkey when the platform is unknown', () => {
    expect(detectPasskeyDeviceName({ userAgent: 'custom-agent', platform: '' })).toBe('Passkey');
  });

  it('adds a stable per-browser suffix so two Macs do not collide', () => {
    const first = new Map<string, string>();
    const second = new Map<string, string>();
    const storage = (map: Map<string, string>): Storage => ({
      getItem: (key) => map.get(key) ?? null,
      setItem: (key, value) => void map.set(key, value),
      removeItem: () => {},
      clear: () => map.clear(),
      key: () => null,
      length: 0,
    });
    const hints = {
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36',
      platform: 'MacIntel',
    };
    const a = buildPasskeyName(hints, storage(first));
    const b = buildPasskeyName(hints, storage(second));
    expect(a).toMatch(/^macOS · Chrome · [0-9A-F]{4}$/);
    expect(b).toMatch(/^macOS · Chrome · [0-9A-F]{4}$/);
    expect(a).not.toBe(b);
    expect(buildPasskeyName(hints, storage(first))).toBe(a);
    expect(getPasskeyDeviceSuffix(storage(first))).toBe(a.slice(-4));
  });
});
