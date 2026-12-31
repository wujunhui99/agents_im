import type {
  AuthenticationResponseJSON,
  PublicKeyCredentialCreationOptionsJSON,
  PublicKeyCredentialRequestOptionsJSON,
  RegistrationResponseJSON,
} from '@simplewebauthn/browser';
import { createApiClient, type ApiClient } from './client';
import type { AuthResponse } from './auth';

/** WebAuthn publicKey options（已由 BFF 解包，不含外层 publicKey）。 */
export type PasskeyOptions = {
  ceremony_id: string;
  public_key: PublicKeyCredentialCreationOptionsJSON | PublicKeyCredentialRequestOptionsJSON;
  expires_in_seconds: number;
};

export type PasskeyCredential = {
  id: string;
  name: string;
  created_at: string;
  last_used_at?: string;
  backup_eligible: boolean;
  backup_state: boolean;
  transports: string[];
};

export type PasskeyListData = {
  credentials: PasskeyCredential[];
  fallback_login_available: boolean;
};

export type PasskeyRevokeData = {
  revoked: boolean;
  remaining_count: number;
};

export type PasskeyApi = {
  beginLogin(): Promise<PasskeyOptions>;
  finishLogin(ceremonyId: string, credential: AuthenticationResponseJSON, device?: string): Promise<AuthResponse>;
  beginRegistration(): Promise<PasskeyOptions>;
  finishRegistration(
    ceremonyId: string,
    credential: RegistrationResponseJSON,
    name?: string,
  ): Promise<PasskeyCredential>;
  list(): Promise<PasskeyListData>;
  rename(passkeyId: string, name: string): Promise<PasskeyCredential>;
  revoke(passkeyId: string): Promise<PasskeyRevokeData>;
};

export function createPasskeyApi(api: ApiClient = createApiClient()): PasskeyApi {
  return {
    beginLogin() {
      return api.post<PasskeyOptions>('/c/auth/passkey/login/begin', undefined, { auth: false });
    },
    finishLogin(ceremonyId, credential, device) {
      return api.post<AuthResponse>(
        '/c/auth/passkey/login/finish',
        { ceremony_id: ceremonyId, credential_json: JSON.stringify(credential), device },
        { auth: false },
      );
    },
    beginRegistration() {
      return api.post<PasskeyOptions>('/c/auth/passkey/register/begin');
    },
    finishRegistration(ceremonyId, credential, name) {
      return api.post<PasskeyCredential>('/c/auth/passkey/register/finish', {
        ceremony_id: ceremonyId,
        credential_json: JSON.stringify(credential),
        name,
      });
    },
    list() {
      return api.get<PasskeyListData>('/c/auth/passkey/credentials');
    },
    rename(passkeyId, name) {
      return api.patch<PasskeyCredential>(`/c/auth/passkey/credentials/${encodeURIComponent(passkeyId)}`, { name });
    },
    revoke(passkeyId) {
      return api.delete<PasskeyRevokeData>(`/c/auth/passkey/credentials/${encodeURIComponent(passkeyId)}`);
    },
  };
}
