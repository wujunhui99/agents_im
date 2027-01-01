import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { OrganizationsPage } from './OrganizationsPage';
import type { Organization, OrganizationsApi } from '../api/organizations';

const organization: Organization = {
  org_id: 'org_0000000000000000000001',
  name: 'Agents Team',
  description: '协作团队',
  max_members: 200,
  member_count: 2,
  current_user_role: 'owner',
  invite_code: 'invite-code',
  created_at: '2026-12-04T00:00:00Z',
  updated_at: '2026-12-04T00:00:00Z',
  status: 'active',
};

function makeApi(overrides: Partial<OrganizationsApi> = {}): OrganizationsApi {
  return {
    listOrganizations: vi.fn(async () => ({ organizations: [organization] })),
    getOrganization: vi.fn(async () => organization),
    createOrganization: vi.fn(async () => organization),
    updateOrganization: vi.fn(async () => organization),
    joinOrganization: vi.fn(async () => ({
      member: {
        org_id: organization.org_id,
        account_id: 'hum_00000000000000000000AA',
        role: 'member',
        status: 'active',
        joined_at: '2026-12-04T00:00:00Z',
      },
      already_member: false,
    })),
    leaveOrganization: vi.fn(async () => ({
      member: {
        org_id: organization.org_id,
        account_id: 'hum_00000000000000000000AA',
        role: 'member',
        status: 'left',
        joined_at: '2026-12-04T00:00:00Z',
      },
      already_member: false,
    })),
    addMember: vi.fn(async () => ({
      member: {
        org_id: organization.org_id,
        account_id: 'hum_00000000000000000000BB',
        role: 'member',
        status: 'active',
        joined_at: '2026-12-04T00:00:00Z',
        display_name: 'Added Member',
      },
      already_member: false,
    })),
    removeMember: vi.fn(async () => ({
      member: {
        org_id: organization.org_id,
        account_id: 'hum_00000000000000000000BB',
        role: 'member',
        status: 'left',
        joined_at: '2026-12-04T00:00:00Z',
      },
      already_member: false,
    })),
    listMembers: vi.fn(async () => ({
      org_id: organization.org_id,
      members: [
        {
          org_id: organization.org_id,
          account_id: 'hum_00000000000000000000AA',
          role: 'owner',
          status: 'active',
          joined_at: '2026-12-04T00:00:00Z',
          display_name: 'Owner',
          account_kind: 'human',
        },
        {
          org_id: organization.org_id,
          account_id: 'agt_00000000000000000000BB',
          role: 'member',
          status: 'active',
          joined_at: '2026-12-04T00:00:00Z',
          display_name: 'Agent',
          account_kind: 'agent',
        },
      ],
      total: 2,
      limit: 50,
      offset: 0,
    })),
    listOrganizationAgents: vi.fn(async () => ({
      org_id: organization.org_id,
      agents: [
        {
          agent_id: 'agt_00000000000000000000AA',
          owner_account_id: 'hum_00000000000000000000AA',
          display_name: 'Ops Agent',
          description: 'Runs deployments',
          capabilities: ['ops', 'shell'],
          model: 'deepseek-x',
        },
      ],
      total: 1,
      limit: 50,
      offset: 0,
    })),
    getOrganizationAgentPolicy: vi.fn(async () => ({
      policy: {
        org_id: organization.org_id,
        agent_directory_enabled: true,
        agent_auto_connect_enabled: false,
        current_user_role: 'owner',
      },
    })),
    updateOrganizationAgentPolicy: vi.fn(async (_orgId, policy) => ({
      policy: {
        org_id: organization.org_id,
        agent_directory_enabled: policy.agent_directory_enabled,
        agent_auto_connect_enabled: policy.agent_auto_connect_enabled,
        current_user_role: 'owner',
      },
    })),
    ...overrides,
  };
}

describe('OrganizationsPage', () => {
  it('shows personal mode, lists organizations, and switches the current organization', async () => {
    const user = userEvent.setup();
    const onSelectOrganization = vi.fn();
    const api = makeApi();
    render(<OrganizationsPage api={api} context={null} onSelectOrganization={onSelectOrganization} />);

    expect(await screen.findByText('个人模式')).toBeInTheDocument();
    expect(await screen.findByText('Agents Team')).toBeInTheDocument();
    expect(screen.getByText(/个人模式：单聊与独立群完整可用/)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /切换到 Agents Team/ }));
    expect(onSelectOrganization).toHaveBeenCalledWith({ id: organization.org_id, name: organization.name });
  });

  it('distinguishes duplicate organization names by short id in row and switch labels', async () => {
    const duplicate: Organization = {
      ...organization,
      org_id: 'org_0000000000000000000002',
      invite_code: 'invite-code-2',
    };
    const api = makeApi({
      listOrganizations: vi.fn(async () => ({ organizations: [organization, duplicate] })),
    });

    render(<OrganizationsPage api={api} context={null} onSelectOrganization={vi.fn()} />);

    await screen.findAllByText('Agents Team');
    const switches = screen.getAllByRole('button', { name: /切换到 Agents Team/ });
    expect(switches).toHaveLength(2);
    expect(switches[0]).toHaveAttribute('aria-label', '切换到 Agents Team（ID 00000001）');
    expect(switches[1]).toHaveAttribute('aria-label', '切换到 Agents Team（ID 00000002）');
    expect(screen.getAllByText(/ID 0000000[12]/)).toHaveLength(2);
  });

  it('clears a stale organization context when the account is no longer a member', async () => {
    const onSelectOrganization = vi.fn();
    render(
      <OrganizationsPage
        api={makeApi()}
        context={{ id: 'org_0000000000000000000099', name: '已退出的组织' }}
        onSelectOrganization={onSelectOrganization}
      />,
    );

    await waitFor(() => expect(onSelectOrganization).toHaveBeenCalledWith(null));
  });

  it('creates an organization and switches into the organization context', async () => {
    const user = userEvent.setup();
    const onSelectOrganization = vi.fn();
    const createOrganization = vi.fn(async () => organization);
    const api = makeApi({ createOrganization });
    render(<OrganizationsPage api={api} context={null} onSelectOrganization={onSelectOrganization} />);

    await user.type(await screen.findByLabelText('组织名称'), 'Agents Team');
    await user.click(screen.getByRole('button', { name: '创建组织' }));

    await waitFor(() =>
      expect(createOrganization).toHaveBeenCalledWith(expect.objectContaining({ name: 'Agents Team', max_members: 200 })),
    );
    expect(onSelectOrganization).toHaveBeenCalledWith({ id: organization.org_id, name: organization.name });
    expect(await screen.findByText(/已创建组织/)).toBeInTheDocument();
  });

  it('joins by invite code and loads the member list with human and agent peers', async () => {
    const user = userEvent.setup();
    const onSelectOrganization = vi.fn();
    const api = makeApi();
    render(<OrganizationsPage api={api} context={null} onSelectOrganization={onSelectOrganization} />);

    await user.type(await screen.findByLabelText('邀请码'), 'invite-code');
    await user.click(screen.getByRole('button', { name: '加入组织' }));

    await waitFor(() => expect(api.joinOrganization).toHaveBeenCalledWith('invite-code'));
    expect(await screen.findByText('Owner')).toBeInTheDocument();
    expect(await screen.findByText('Agent')).toBeInTheDocument();
    expect(onSelectOrganization).toHaveBeenCalled();
  });
  it('shows org Agent policy/directory and saves admin policy changes', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<OrganizationsPage api={api} context={{ id: organization.org_id, name: organization.name }} onSelectOrganization={vi.fn()} />);

    expect(await screen.findByText('Ops Agent')).toBeInTheDocument();
    expect(screen.getByText('Runs deployments')).toBeInTheDocument();
    expect(screen.getByRole('list', { name: 'Ops Agent 的能力' })).toHaveTextContent('ops');
    const autoConnect = screen.getByLabelText('启用 Agent 自动互联');
    expect(autoConnect).not.toBeChecked();
    await user.click(autoConnect);
    await user.click(screen.getByRole('button', { name: '保存策略' }));
    await waitFor(() =>
      expect(api.updateOrganizationAgentPolicy).toHaveBeenCalledWith(organization.org_id, {
        agent_directory_enabled: true,
        agent_auto_connect_enabled: true,
      }),
    );
    expect(await screen.findByText('已保存 Agent 网络策略')).toBeInTheDocument();
  });

  it('shows the disabled directory message when the policy is off', async () => {
    const api = makeApi({
      getOrganizationAgentPolicy: vi.fn(async () => ({
        policy: {
          org_id: organization.org_id,
          agent_directory_enabled: false,
          agent_auto_connect_enabled: false,
          current_user_role: 'member',
        },
      })),
    });
    render(<OrganizationsPage api={api} context={{ id: organization.org_id, name: organization.name }} onSelectOrganization={vi.fn()} />);
    expect(await screen.findByText('管理员尚未开启 Agent 目录')).toBeInTheDocument();
    expect(screen.queryByText('Ops Agent')).not.toBeInTheDocument();
  });

  it('hides business IDs in organization lists and shows them in item details', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<OrganizationsPage api={api} context={{ id: organization.org_id, name: organization.name }} onSelectOrganization={vi.fn()} />);

    expect(await screen.findByText('Ops Agent')).toBeInTheDocument();
    expect(await screen.findByText('Owner')).toBeInTheDocument();
    expect(screen.queryByText('agt_00000000000000000000AA')).not.toBeInTheDocument();
    expect(screen.queryByText('agt_00000000000000000000BB')).not.toBeInTheDocument();
    expect(screen.queryByText('hum_00000000000000000000AA')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '查看 Agent Ops Agent 的详情' }));
    let dialog = await screen.findByRole('dialog', { name: 'Agent 详情：Ops Agent' });
    expect(within(dialog).getByText('agt_00000000000000000000AA')).toBeInTheDocument();
    expect(within(dialog).getByText('hum_00000000000000000000AA')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    await user.click(screen.getByRole('button', { name: '查看成员 Agent 的详情' }));
    dialog = await screen.findByRole('dialog', { name: '成员详情：Agent' });
    expect(within(dialog).getByText('agt_00000000000000000000BB')).toBeInTheDocument();
  });

  it('shows the added member name instead of the account id', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<OrganizationsPage api={api} context={{ id: organization.org_id, name: organization.name }} onSelectOrganization={vi.fn()} />);

    expect(await screen.findByText('Owner')).toBeInTheDocument();
    await user.type(screen.getByLabelText('邀请成员（account_id：hum_ / agt_ 或数字 id）'), 'hum_00000000000000000000BB');
    await user.click(screen.getByRole('button', { name: '添加成员' }));

    expect(await screen.findByText('已添加成员 Added Member')).toBeInTheDocument();
    expect(screen.queryByText('已添加成员 hum_00000000000000000000BB')).not.toBeInTheDocument();
  });
});
