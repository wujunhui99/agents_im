import { afterEach, describe, expect, it, vi } from 'vitest';
import { buildPasskeyName, detectPasskeyDeviceName, getPasskeyDeviceSuffix } from './deviceName';

const DEVICE_ID_KEY = 'agents-im.passkey.deviceId.v1';
const MAC_HINTS = {
  userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36',
  platform: 'MacIntel',
};

function memoryStorage(initial: Record<string, string> = {}) {
  const map = new Map(Object.entries(initial));
  const storage = {
    getItem: (key: string) => map.get(key) ?? null,
    setItem: (key: string, value: string) => void map.set(key, value),
    removeItem: (key: string) => void map.delete(key),
    clear: () => map.clear(),
    key: () => null,
    length: 0,
  } as unknown as Storage;
  return { storage, map };
}

/** Deterministic stand-in for crypto.getRandomValues, consumed per call. */
function stubRandomBytes(...batches: number[][]) {
  let calls = 0;
  vi.stubGlobal('crypto', {
    getRandomValues: (array: Uint8Array) => {
      const batch = batches[Math.min(calls, batches.length - 1)];
      calls += 1;
      array.set(batch.slice(0, array.length));
      return array;
    },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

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
    stubRandomBytes([0x7f, 0x3a, 0x01, 0x02], [0xa1, 0xb2, 0x03, 0x04]);
    const firstProfile = memoryStorage();
    const secondProfile = memoryStorage();

    const first = buildPasskeyName(MAC_HINTS, firstProfile.storage);
    expect(first).toBe('macOS · Chrome · 7F3A');
    // Repeated registrations in one profile reuse the stored suffix.
    expect(buildPasskeyName(MAC_HINTS, firstProfile.storage)).toBe(first);
    expect(getPasskeyDeviceSuffix(firstProfile.storage)).toBe('7F3A');

    const second = buildPasskeyName(MAC_HINTS, secondProfile.storage);
    expect(second).toBe('macOS · Chrome · A1B2');
    expect(second).not.toBe(first);
  });

  it('gets a new suffix after site data is cleared', () => {
    stubRandomBytes([0x11, 0x22, 0x33, 0x44], [0x55, 0x66, 0x77, 0x88]);
    const { storage, map } = memoryStorage();

    expect(getPasskeyDeviceSuffix(storage)).toBe('1122');
    map.clear(); // browser "clear site data" drops localStorage
    expect(getPasskeyDeviceSuffix(storage)).toBe('5566');
  });

  it('replaces a corrupt stored device id instead of reusing it', () => {
    stubRandomBytes([0xab, 0xcd, 0x12, 0x34]);
    const { storage, map } = memoryStorage({ [DEVICE_ID_KEY]: 'not-a-valid-id' });

    expect(getPasskeyDeviceSuffix(storage)).toBe('ABCD');
    expect(map.get(DEVICE_ID_KEY)).toBe('abcd1234');
  });

  it('degrades to ???? when storage is unavailable', () => {
    const throwing = {
      getItem: () => {
        throw new Error('storage denied');
      },
      setItem: () => {},
    } as unknown as Storage;

    expect(getPasskeyDeviceSuffix(throwing)).toBe('????');
    expect(buildPasskeyName(MAC_HINTS, throwing)).toBe('macOS · Chrome · ????');
  });
});
