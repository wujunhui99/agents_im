import { createApiClient, type ApiClient } from './client';

export type UserProfile = {
  user_id: string;
  email?: string;
  display_name: string;
  name?: string;
  gender: string;
  birth_date: string;
  region: string;
  account_type?: 'user' | 'agent' | 'admin' | 'test';
  avatar_media_id?: string;
  avatar_url?: string;
  avatar_url_expires_at?: number;
  created_at?: string;
  updated_at?: string;
};

export type UserProfilePatch = Partial<Pick<UserProfile, 'display_name' | 'name' | 'gender' | 'birth_date' | 'region'>>;

export type EmailExistsResponse = {
  exists: boolean;
  email: string;
};

export type UserApi = {
  getCurrentUser: () => Promise<UserProfile>;
  patchCurrentUser: (patch: UserProfilePatch) => Promise<UserProfile>;
  patchCurrentUserAvatar: (mediaId: string) => Promise<UserProfile>;
  emailExists: (email: string) => Promise<EmailExistsResponse>;
  getPublicProfileByEmail: (email: string) => Promise<UserProfile>;
};

const mutableProfileKeys = ['display_name', 'name', 'gender', 'birth_date', 'region'] as const;

export function toUserProfilePatch(input: Record<string, unknown>): UserProfilePatch {
  const patch = mutableProfileKeys.reduce<Record<string, unknown>>((nextPatch, key) => {
    const value = input[key];
    if (value !== undefined) {
      nextPatch[key] = value;
    }
    return nextPatch;
  }, {});

  return patch as UserProfilePatch;
}

export function createUserApi(api: ApiClient = createApiClient()): UserApi {
  return {
    getCurrentUser() {
      return api.get<UserProfile>('/c/auth/me');
    },
    patchCurrentUser(input) {
      return api.patch<UserProfile>('/c/auth/me', toUserProfilePatch(input as Record<string, unknown>));
    },
    patchCurrentUserAvatar(mediaId) {
      return api.patch<UserProfile>('/c/auth/me/avatar', { mediaId });
    },
    emailExists(email) {
      const params = new URLSearchParams({ email });
      return api.get<EmailExistsResponse>(`/c/auth/users/exists?${params.toString()}`, { auth: false });
    },
    getPublicProfileByEmail(email) {
      return api.get<UserProfile>(`/c/auth/users/${encodeURIComponent(email)}`, { auth: false });
    },
  };
}

export const defaultUserApi = createUserApi();
