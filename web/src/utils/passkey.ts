import type {
  AuthenticationResponseJSON,
  PublicKeyCredentialCreationOptionsJSON,
  PublicKeyCredentialRequestOptionsJSON,
  RegistrationResponseJSON,
} from '@simplewebauthn/browser';
import { AUTH_DEVICE, type AuthResponse } from '../api/auth';
import type { PasskeyApi, PasskeyCredential } from '../api/passkey';

type PasskeyGlobal = {
  PublicKeyCredential?: unknown;
};

/**
 * 能力检测只看 WebAuthn API 是否存在；不调用
 * isUserVerifyingPlatformAuthenticatorAvailable，因为外接安全密钥/跨设备同样可用。
 */
export function isPasskeySupported(scope: PasskeyGlobal | undefined = globalThis as PasskeyGlobal): boolean {
  try {
    return Boolean(scope && typeof scope.PublicKeyCredential === 'function');
  } catch {
    return false;
  }
}

/** WebAuthn 取消/超时在浏览器里统一表现为 NotAllowedError 或 AbortError。 */
export function isPasskeyCancelled(error: unknown): boolean {
  // 浏览器抛的是 DOMException（多数实现继承 Error，但不要依赖 instanceof）。
  if (typeof error !== 'object' || error === null) {
    return false;
  }
  const name = (error as { name?: unknown }).name;
  return name === 'NotAllowedError' || name === 'AbortError';
}

/**
 * Passkey 登录：begin -> navigator.credentials.get -> finish。
 * 不发送 OTP、不预填邮箱、不自动提交其它登录方式。
 */
export async function runPasskeyLogin(api: PasskeyApi): Promise<AuthResponse> {
  const options = await api.beginLogin();
  const { startAuthentication } = await import('@simplewebauthn/browser');
  const credential = (await startAuthentication({
    optionsJSON: options.public_key as PublicKeyCredentialRequestOptionsJSON,
  })) as AuthenticationResponseJSON;
  return api.finishLogin(options.ceremony_id, credential, AUTH_DEVICE);
}

/** Passkey 注册：begin -> navigator.credentials.create -> finish。 */
export async function runPasskeyRegistration(api: PasskeyApi, name?: string): Promise<PasskeyCredential> {
  const options = await api.beginRegistration();
  const { startRegistration } = await import('@simplewebauthn/browser');
  const credential = (await startRegistration({
    optionsJSON: options.public_key as PublicKeyCredentialCreationOptionsJSON,
  })) as RegistrationResponseJSON;
  return api.finishRegistration(options.ceremony_id, credential, name?.trim() || undefined);
}
