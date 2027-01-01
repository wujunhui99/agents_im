import { describe, expect, it, vi } from 'vitest';
import type { PasskeyApi } from '../api/passkey';

const webauthn = vi.hoisted(() => ({
  startAuthentication: vi.fn(),
  startRegistration: vi.fn(),
}));

vi.mock('@simplewebauthn/browser', () => webauthn);

import { isPasskeyCancelled, isPasskeySupported, runPasskeyLogin, runPasskeyRegistration } from './passkey';

function fakeApi(overrides: Partial<PasskeyApi> = {}): PasskeyApi {
  return {
    beginLogin: vi.fn().mockResolvedValue({ ceremony_id: 'ceremony-login', public_key: { challenge: 'abc' }, expires_in_seconds: 300 }),
    finishLogin: vi.fn().mockResolvedValue({ user_id: 'hum_1', email: 'a@example.test', token: 'token' }),
    beginRegistration: vi
      .fn()
      .mockResolvedValue({ ceremony_id: 'ceremony-register', public_key: { challenge: 'xyz' }, expires_in_seconds: 300 }),
    finishRegistration: vi
      .fn()
      .mockResolvedValue({ id: 'pk_1', name: 'Passkey', created_at: '2026-01-01T00:00:00Z', backup_eligible: true, backup_state: true, transports: ['internal'] }),
    list: vi.fn().mockResolvedValue({ credentials: [], fallback_login_available: true }),
    rename: vi.fn(),
    revoke: vi.fn(),
    ...overrides,
  };
}

describe('passkey support detection', () => {
  it('detects PublicKeyCredential without requiring a platform authenticator', () => {
    expect(isPasskeySupported({ PublicKeyCredential: function PublicKeyCredential() {} })).toBe(true);
    expect(isPasskeySupported({})).toBe(false);
    expect(isPasskeySupported(undefined)).toBe(false);
  });

  it('treats a throwing credential getter as unsupported', () => {
    const scope = {
      get PublicKeyCredential(): unknown {
        throw new Error('blocked');
      },
    };
    expect(isPasskeySupported(scope)).toBe(false);
  });
});

describe('passkey cancellation detection', () => {
  it('classifies browser cancel/timeout errors', () => {
    const cancelled = new Error('cancelled');
    cancelled.name = 'NotAllowedError';
    const aborted = new Error('aborted');
    aborted.name = 'AbortError';
    expect(isPasskeyCancelled(cancelled)).toBe(true);
    expect(isPasskeyCancelled(aborted)).toBe(true);
    expect(isPasskeyCancelled(new Error('boom'))).toBe(false);
    expect(isPasskeyCancelled('cancelled')).toBe(false);
  });
});

describe('passkey ceremonies', () => {
  it('runs begin -> startAuthentication -> finish for login', async () => {
    const api = fakeApi();
    webauthn.startAuthentication.mockResolvedValue({ id: 'credential-1' } as never);

    const response = await runPasskeyLogin(api);

    expect(api.beginLogin).toHaveBeenCalledTimes(1);
    expect(webauthn.startAuthentication).toHaveBeenCalledWith({ optionsJSON: { challenge: 'abc' } });
    expect(api.finishLogin).toHaveBeenCalledWith('ceremony-login', { id: 'credential-1' }, 'web');
    expect(response.token).toBe('token');
  });

  it('does not fall back to another login method when the user cancels', async () => {
    const api = fakeApi();
    const cancelled = new Error('cancelled');
    cancelled.name = 'NotAllowedError';
    webauthn.startAuthentication.mockRejectedValue(cancelled);
    await expect(runPasskeyLogin(api)).rejects.toBe(cancelled);
    expect(api.finishLogin).not.toHaveBeenCalled();
  });

  it('runs begin -> startRegistration -> finish for registration and trims the name', async () => {
    const api = fakeApi();
    webauthn.startRegistration.mockResolvedValue({ id: 'credential-2' } as never);

    const credential = await runPasskeyRegistration(api, '  Laptop  ');

    expect(webauthn.startRegistration).toHaveBeenCalledWith({ optionsJSON: { challenge: 'xyz' } });
    expect(api.finishRegistration).toHaveBeenCalledWith('ceremony-register', { id: 'credential-2' }, 'Laptop');
    expect(credential.id).toBe('pk_1');
  });
});
