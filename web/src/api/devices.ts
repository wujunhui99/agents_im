import { createApiClient, type ApiClient } from './client';

/** One active login session/device. Never contains a token or secret. */
export type LoginDevice = {
  /** Session id (JWT jti); the revoke handle. */
  id: string;
  /** Coarse platform claim (macos/windows/...); display device_name instead. */
  device?: string;
  /** Human label derived server-side from the User-Agent, e.g. "macOS · Chrome". */
  device_name: string;
  ip?: string;
  user_agent?: string;
  auth_provider?: string;
  current: boolean;
  /** RFC3339 UTC; empty for a pre-migration token shown via live-request fallback. */
  created_at?: string;
  last_seen_at?: string;
};

export type DeviceListData = {
  total: number;
  devices: LoginDevice[];
};

export type DeviceRevokeData = {
  id: string;
  revoked: boolean;
};

export type LogoutAllData = {
  revoked_count: number;
  kept_current: boolean;
};

export type DevicesApi = {
  list(): Promise<DeviceListData>;
  revoke(deviceId: string): Promise<DeviceRevokeData>;
  /** Revoke every session (default) or every session except the current one. */
  logoutAll(keepCurrent?: boolean): Promise<LogoutAllData>;
};

export function createDevicesApi(api: ApiClient = createApiClient()): DevicesApi {
  return {
    list() {
      return api.get<DeviceListData>('/auth/devices');
    },
    revoke(deviceId) {
      return api.delete<DeviceRevokeData>(`/auth/devices/${encodeURIComponent(deviceId)}`);
    },
    logoutAll(keepCurrent = false) {
      return api.post<LogoutAllData>('/auth/logout-all', { keep_current: keepCurrent });
    },
  };
}
