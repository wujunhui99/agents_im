import { createApiClient, type ApiClient } from './client';

export type Group = {
  group_id: string;
  name: string;
  description: string;
  announcement?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  creator_user_id: string;
  current_user_role?: GroupRole;
  created_at: string;
  updated_at: string;
};

export type GroupRole = 'owner' | 'admin' | 'member' | string;

export type GroupMember = {
  group_id: string;
  user_id: string;
  role?: GroupRole;
  state: string;
  joined_at: string;
  left_at: string;
  display_name?: string;
  name?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  avatar_url_expires_at?: number;
};

export type CreateGroupRequest = {
  name: string;
  description?: string;
  member_user_ids?: string[];
  /** 可选：非空时创建组织群（要求创建者是该组织成员）。 */
  org_id?: string;
};

export type UpdateGroupRequest = {
  name?: string;
  description?: string;
  announcement?: string;
};

export type MemberData = {
  member: GroupMember;
  already_member: boolean;
};

export type ListMembersData = {
  group_id: string;
  members: GroupMember[];
};

export type ListGroupsData = {
  groups: Group[];
};

export type GroupsApi = {
  listGroups: (orgId?: string) => Promise<ListGroupsData>;
  getGroup: (groupId: string) => Promise<Group>;
  createGroup: (request: CreateGroupRequest) => Promise<Group>;
  updateGroup: (groupId: string, request: UpdateGroupRequest) => Promise<Group>;
  joinGroup: (groupId: string, userId?: string) => Promise<MemberData>;
  leaveGroup: (groupId: string) => Promise<MemberData>;
  kickMember: (groupId: string, userId: string) => Promise<MemberData>;
  listMembers: (groupId: string) => Promise<ListMembersData>;
};

export function createGroupsApi(api: ApiClient = createApiClient()): GroupsApi {
  return {
    listGroups(orgId?: string) {
      // 当前组织上下文只影响查询范围：query 参数 + X-Org-ID header 双写，
      // 服务端不把它写进 JWT，也不改变身份。
      const trimmed = orgId?.trim();
      return api.get<ListGroupsData>(`/c/social/groups${trimmed ? `?org_id=${encodeURIComponent(trimmed)}` : ''}`, {
        headers: trimmed ? { 'X-Org-ID': trimmed } : undefined,
      });
    },
    getGroup(groupId: string) {
      return api.get<Group>(`/c/social/groups/${encodeURIComponent(groupId)}`);
    },
    createGroup(request: CreateGroupRequest) {
      return api.post<Group>('/c/social/groups', request);
    },
    updateGroup(groupId: string, request: UpdateGroupRequest) {
      return api.patch<Group>(`/c/social/groups/${encodeURIComponent(groupId)}`, request);
    },
    joinGroup(groupId: string, userId?: string) {
      return api.post<MemberData>(`/c/social/groups/${encodeURIComponent(groupId)}/members`, userId ? { user_id: userId } : {});
    },
    leaveGroup(groupId: string) {
      return api.delete<MemberData>(`/c/social/groups/${encodeURIComponent(groupId)}/members/me`);
    },
    kickMember(groupId: string, userId: string) {
      return api.delete<MemberData>(`/c/social/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(userId)}`);
    },
    listMembers(groupId: string) {
      return api.get<ListMembersData>(`/c/social/groups/${encodeURIComponent(groupId)}/members`);
    },
  };
}
