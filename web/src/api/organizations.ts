import { createApiClient, type ApiClient } from './client';

export type Organization = {
  org_id: string;
  name: string;
  description: string;
  avatar_media_id?: string;
  avatar_url?: string;
  max_members: number;
  member_count: number;
  current_user_role?: OrganizationRole;
  invite_code?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
  status: string;
};

export type OrganizationRole = 'owner' | 'admin' | 'member' | string;

export type OrganizationMember = {
  org_id: string;
  account_id: string;
  role: OrganizationRole;
  status: string;
  joined_at: string;
  display_name?: string;
  name?: string;
  avatar_media_id?: string;
  avatar_url?: string;
  account_kind?: 'human' | 'agent' | string;
};

export type OrganizationAgent = {
  agent_id: string;
  owner_account_id: string;
  display_name?: string;
  name?: string;
  description?: string;
  capabilities: string[];
  model?: string;
  avatar_media_id?: string;
  avatar_url?: string;
};

export type OrganizationAgentPolicy = {
  org_id: string;
  agent_directory_enabled: boolean;
  agent_auto_connect_enabled: boolean;
  current_user_role?: OrganizationRole;
};

export type ListOrganizationAgentsData = {
  org_id: string;
  agents: OrganizationAgent[];
  total: number;
  limit: number;
  offset: number;
};

export type CreateOrganizationRequest = {
  name: string;
  description?: string;
  max_members?: number;
  avatar_media_id?: string;
};

export type UpdateOrganizationRequest = {
  name?: string;
  description?: string;
  max_members?: number;
  avatar_media_id?: string;
};

export type AddOrganizationMemberRequest = {
  account_id: string;
  role?: 'admin' | 'member';
};

export type OrganizationMemberData = {
  member: OrganizationMember;
  already_member: boolean;
};

export type ListOrganizationsData = {
  organizations: Organization[];
};

export type ListOrganizationMembersData = {
  org_id: string;
  members: OrganizationMember[];
  total: number;
  limit: number;
  offset: number;
};

export type OrganizationsApi = {
  listOrganizations: (orgId?: string) => Promise<ListOrganizationsData>;
  getOrganization: (orgId: string) => Promise<Organization>;
  createOrganization: (request: CreateOrganizationRequest) => Promise<Organization>;
  updateOrganization: (orgId: string, request: UpdateOrganizationRequest) => Promise<Organization>;
  joinOrganization: (inviteCode: string) => Promise<OrganizationMemberData>;
  leaveOrganization: (orgId: string) => Promise<OrganizationMemberData>;
  addMember: (orgId: string, request: AddOrganizationMemberRequest) => Promise<OrganizationMemberData>;
  removeMember: (orgId: string, accountId: string) => Promise<OrganizationMemberData>;
  listMembers: (orgId: string, options?: { limit?: number; offset?: number }) => Promise<ListOrganizationMembersData>;
  listOrganizationAgents: (orgId: string, options?: { limit?: number; offset?: number }) => Promise<ListOrganizationAgentsData>;
  getOrganizationAgentPolicy: (orgId: string) => Promise<{ policy: OrganizationAgentPolicy }>;
  updateOrganizationAgentPolicy: (
    orgId: string,
    policy: { agent_directory_enabled: boolean; agent_auto_connect_enabled: boolean },
  ) => Promise<{ policy: OrganizationAgentPolicy }>;
};

function orgQuery(orgId?: string) {
  const trimmed = orgId?.trim();
  return trimmed ? `?org_id=${encodeURIComponent(trimmed)}` : '';
}

function pageQuery(options?: { limit?: number; offset?: number }) {
  const params = new URLSearchParams();
  if (options?.limit) {
    params.set('limit', String(options.limit));
  }
  if (options?.offset !== undefined) {
    params.set('offset', String(options.offset));
  }
  const query = params.toString();
  return query ? `?${query}` : '';
}

export function createOrganizationsApi(api: ApiClient = createApiClient()): OrganizationsApi {
  return {
    listOrganizations(orgId?: string) {
      return api.get<ListOrganizationsData>(`/c/social/organizations${orgQuery(orgId)}`, {
        headers: orgId ? { 'X-Org-ID': orgId } : undefined,
      });
    },
    getOrganization(orgId: string) {
      return api.get<Organization>(`/c/social/organizations/${encodeURIComponent(orgId)}`);
    },
    createOrganization(request: CreateOrganizationRequest) {
      return api.post<Organization>('/c/social/organizations', request);
    },
    updateOrganization(orgId: string, request: UpdateOrganizationRequest) {
      return api.patch<Organization>(`/c/social/organizations/${encodeURIComponent(orgId)}`, request);
    },
    joinOrganization(inviteCode: string) {
      return api.post<OrganizationMemberData>('/c/social/organizations/join', { invite_code: inviteCode });
    },
    leaveOrganization(orgId: string) {
      return api.post<OrganizationMemberData>(`/c/social/organizations/${encodeURIComponent(orgId)}/leave`, {});
    },
    addMember(orgId: string, request: AddOrganizationMemberRequest) {
      return api.post<OrganizationMemberData>(`/c/social/organizations/${encodeURIComponent(orgId)}/members`, request);
    },
    removeMember(orgId: string, accountId: string) {
      return api.delete<OrganizationMemberData>(
        `/c/social/organizations/${encodeURIComponent(orgId)}/members/${encodeURIComponent(accountId)}`,
      );
    },
    listMembers(orgId: string, options?: { limit?: number; offset?: number }) {
      return api.get<ListOrganizationMembersData>(
        `/c/social/organizations/${encodeURIComponent(orgId)}/members${pageQuery(options)}`,
      );
    },
    listOrganizationAgents(orgId: string, options?: { limit?: number; offset?: number }) {
      return api.get<ListOrganizationAgentsData>(
        `/c/social/organizations/${encodeURIComponent(orgId)}/agents${pageQuery(options)}`,
      );
    },
    getOrganizationAgentPolicy(orgId: string) {
      return api.get<{ policy: OrganizationAgentPolicy }>(
        `/c/social/organizations/${encodeURIComponent(orgId)}/agent-policy`,
      );
    },
    updateOrganizationAgentPolicy(
      orgId: string,
      policy: { agent_directory_enabled: boolean; agent_auto_connect_enabled: boolean },
    ) {
      return api.put<{ policy: OrganizationAgentPolicy }>(
        `/c/social/organizations/${encodeURIComponent(orgId)}/agent-policy`,
        policy,
      );
    },
  };
}
