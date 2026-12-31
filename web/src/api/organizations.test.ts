import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createOrganizationsApi } from './organizations';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

const organization = {
  org_id: 'org_0000000000000000000001',
  name: 'Agents Team',
  description: 'team',
  max_members: 200,
  member_count: 1,
  current_user_role: 'owner',
  invite_code: 'invite-code',
  created_at: '2026-12-04T00:00:00Z',
  updated_at: '2026-12-04T00:00:00Z',
  status: 'active',
};

const member = {
  org_id: organization.org_id,
  account_id: 'hum_00000000000000000000AA',
  role: 'member',
  status: 'active',
  joined_at: '2026-12-04T00:00:00Z',
  account_kind: 'human',
};

describe('organizations API adapter', () => {
  it('creates an organization with the authenticated token', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: organization }),
    );
    const api = createOrganizationsApi(createApiClient({ baseUrl: 'http://api.test', getToken: () => 'token', fetchImpl: fetcher }));

    await expect(api.createOrganization({ name: 'Agents Team', max_members: 200 })).resolves.toEqual(organization);
    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/social/organizations',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ name: 'Agents Team', max_members: 200 }),
        headers: expect.objectContaining({ Authorization: 'Bearer token' }),
      }),
    );
  });

  it('passes the current organization context as query and X-Org-ID header on list', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { organizations: [organization] } }),
    );
    const api = createOrganizationsApi(createApiClient({ baseUrl: 'http://api.test', getToken: () => 'token', fetchImpl: fetcher }));

    await api.listOrganizations(organization.org_id);
    expect(fetcher).toHaveBeenCalledWith(
      `http://api.test/c/social/organizations?org_id=${encodeURIComponent(organization.org_id)}`,
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ 'X-Org-ID': organization.org_id }),
      }),
    );
  });

  it('paginates members and supports add/remove/leave/join endpoints', async () => {
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/organizations/join')) {
        return jsonResponse({ code: 'OK', message: 'ok', data: { member, already_member: false } });
      }
      if (url.includes('/members/hum_')) {
        return jsonResponse({ code: 'OK', message: 'ok', data: { member, already_member: false } });
      }
      if (url.includes('/leave')) {
        return jsonResponse({ code: 'OK', message: 'ok', data: { member, already_member: false } });
      }
      if (url.includes('/members?')) {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { org_id: organization.org_id, members: [member], total: 1, limit: 20, offset: 0 },
        });
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: { member, already_member: false } });
    });
    const api = createOrganizationsApi(createApiClient({ baseUrl: 'http://api.test', getToken: () => 'token', fetchImpl: fetcher }));

    await api.listMembers(organization.org_id, { limit: 20, offset: 0 });
    await api.addMember(organization.org_id, { account_id: member.account_id, role: 'admin' });
    await api.removeMember(organization.org_id, member.account_id);
    await api.leaveOrganization(organization.org_id);
    await api.joinOrganization('invite-code');

    const urls = fetcher.mock.calls.map(([input]) => String(input));
    expect(urls[0]).toBe(
      `http://api.test/c/social/organizations/${encodeURIComponent(organization.org_id)}/members?limit=20&offset=0`,
    );
    expect(urls[1]).toBe(`http://api.test/c/social/organizations/${encodeURIComponent(organization.org_id)}/members`);
    expect(urls[2]).toBe(
      `http://api.test/c/social/organizations/${encodeURIComponent(organization.org_id)}/members/${encodeURIComponent(member.account_id)}`,
    );
    expect(urls[3]).toBe(`http://api.test/c/social/organizations/${encodeURIComponent(organization.org_id)}/leave`);
    expect(urls[4]).toBe('http://api.test/c/social/organizations/join');
  });
});
