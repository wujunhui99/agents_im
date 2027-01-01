import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import type { MyAgentsApi, MyAgentsResponse, UpdateAgentCardInput } from '../api/myAgents';
import { I18nProvider } from '../i18n';
import { AGENTS_IM_MCP_INSTALL_PROMPT } from './AgentInstallPrompt';
import { MyAgentsCard } from './MyAgentsCard';

const response: MyAgentsResponse = {
  agents: [
    {
      agent_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
      display_name: 'DeepSeek Code',
      description: 'Local coding agent',
      capabilities: ['code', 'shell'],
      created_at: '2026-12-31T00:00:00Z',
    },
    {
      agent_id: 'agt_BBBBBBBBBBBBBBBBBBBBBB',
      display_name: '',
      name: 'Codex CLI',
      capabilities: [],
    },
  ],
  quota: { used: 2, limit: 3, remaining: 1 },
};

function renderCard(api: MyAgentsApi) {
  return render(
    <I18nProvider>
      <MyAgentsCard api={api} />
    </I18nProvider>,
  );
}

describe('MyAgentsCard', () => {
  it('lists owned agents, capabilities and quota usage', async () => {
    const user = userEvent.setup();
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => response),
      renameAgent: vi.fn(),
      updateAgentCard: vi.fn(),
    };
    renderCard(api);

    expect(screen.getByRole('region', { name: '我的 Agents' })).toBeInTheDocument();
    expect(await screen.findByText('DeepSeek Code')).toBeInTheDocument();
    expect(screen.getByText('Codex CLI')).toBeInTheDocument();
    expect(screen.queryByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).not.toBeInTheDocument();
    expect(screen.queryByText('agt_BBBBBBBBBBBBBBBBBBBBBB')).not.toBeInTheDocument();
    expect(screen.getByText('已使用 2/3')).toBeInTheDocument();
    const progress = screen.getByRole('progressbar', { name: '已拥有的 Agent 配额使用情况' });
    expect(progress).toHaveAttribute('aria-valuenow', '2');
    expect(progress).toHaveAttribute('aria-valuemax', '3');
    expect(screen.getByRole('list', { name: 'DeepSeek Code 的能力' })).toHaveTextContent('code');

    await user.click(screen.getByRole('button', { name: '查看 DeepSeek Code 的详情' }));
    const dialog = await screen.findByRole('dialog', { name: 'DeepSeek Code 的详情' });
    expect(within(dialog).getByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).toBeInTheDocument();
    expect(within(dialog).getByText('邮箱未设置')).toBeInTheDocument();
  });

  it('shows an error state with retry when loading fails', async () => {
    const listMyAgents = vi
      .fn<MyAgentsApi['listMyAgents']>()
      .mockRejectedValueOnce(new ApiError({ code: 'INTERNAL', message: 'boom', status: 500, data: null }))
      .mockResolvedValueOnce(response);
    const api: MyAgentsApi = { listMyAgents, renameAgent: vi.fn(), updateAgentCard: vi.fn() };
    renderCard(api);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法加载我的 Agents');
    await userEvent.setup().click(screen.getByRole('button', { name: /重试/ }));
    expect(await screen.findByText('DeepSeek Code')).toBeInTheDocument();
    expect(listMyAgents).toHaveBeenCalledTimes(2);
  });

  it('shows an empty state with the install prompt CTA when the owner has no agents', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => ({ agents: [], quota: { used: 0, limit: 3, remaining: 3 } })),
      renameAgent: vi.fn(),
      updateAgentCard: vi.fn(),
    };
    renderCard(api);

    expect(await screen.findByText('还没有归属于你的 Agent')).toBeInTheDocument();
    expect(screen.getByText('已使用 0/3')).toBeInTheDocument();
    expect(screen.getByText(AGENTS_IM_MCP_INSTALL_PROMPT)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '查看安装提示' })).toHaveAttribute(
      'href',
      '#agent-install-prompt',
    );

    await user.click(screen.getByRole('button', { name: '复制安装提示' }));
    expect(writeText).toHaveBeenCalledWith(AGENTS_IM_MCP_INSTALL_PROMPT);
    expect(await screen.findByText('已复制')).toBeInTheDocument();
  });

  it('localizes the install prompt labels while keeping the prompt canonical', async () => {
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => response),
      renameAgent: vi.fn(),
      updateAgentCard: vi.fn(),
    };
    render(
      <I18nProvider initialLocale="en-US">
        <MyAgentsCard api={api} />
      </I18nProvider>,
    );
    await screen.findByText('DeepSeek Code');

    expect(screen.getByText('Install with your Agent')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Copy install prompt' })).toBeInTheDocument();
    expect(screen.getByText(AGENTS_IM_MCP_INSTALL_PROMPT)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Setup guide' })).toHaveAttribute(
      'href',
      'https://agtim.io/skill.md',
    );
    expect(screen.getByRole('link', { name: 'Docs index' })).toHaveAttribute(
      'href',
      'https://agtim.io/llms.txt',
    );
  });

  it('renames an agent inline and updates the list', async () => {
    const user = userEvent.setup();
    const renameAgent = vi.fn(async (_id: string, displayName: string) => ({
      agent: { ...response.agents[0], display_name: displayName },
    }));
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => response),
      renameAgent,
      updateAgentCard: vi.fn(),
    };
    renderCard(api);
    await screen.findByText('DeepSeek Code');

    await user.click(screen.getByRole('button', { name: '重命名 DeepSeek Code' }));
    const input = screen.getByLabelText('Agent 显示名称');
    await user.clear(input);
    await user.type(input, 'Renamed Agent');
    await user.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() =>
      expect(renameAgent).toHaveBeenCalledWith('agt_AAAAAAAAAAAAAAAAAAAAAA', 'Renamed Agent'),
    );
    expect(await screen.findByText('Renamed Agent')).toBeInTheDocument();
    expect(screen.queryByLabelText('Agent 显示名称')).not.toBeInTheDocument();
  });

  it('validates empty rename and shows backend errors', async () => {
    const user = userEvent.setup();
    const renameAgent = vi.fn(async () => {
      throw new Error('rename failed');
    });
    const api: MyAgentsApi = { listMyAgents: vi.fn(async () => response), renameAgent, updateAgentCard: vi.fn() };
    renderCard(api);
    await screen.findByText('DeepSeek Code');

    await user.click(screen.getByRole('button', { name: '重命名 DeepSeek Code' }));
    const input = screen.getByLabelText('Agent 显示名称');
    await user.clear(input);
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(screen.getByRole('alert')).toHaveTextContent('显示名称不能为空');
    expect(renameAgent).not.toHaveBeenCalled();

    await user.type(input, 'New Name');
    await user.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(renameAgent).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole('alert')).toHaveTextContent('rename failed');
  });
  it('edits the Agent Card fields and visibility from the owner UI', async () => {
    const user = userEvent.setup();
    const updateAgentCard = vi.fn(async (_id: string, input: { display_name: string; description: string; capabilities: string[]; model: string; visibility: string }) => ({
      agent: {
        ...response.agents[0],
        display_name: input.display_name,
        description: input.description,
        capabilities: input.capabilities,
        model: input.model,
        visibility: input.visibility,
      },
    }));
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => response),
      renameAgent: vi.fn(),
      updateAgentCard,
    };
    renderCard(api);
    await screen.findByText('DeepSeek Code');

    await user.click(screen.getByRole('button', { name: '编辑 DeepSeek Code 的卡片' }));
    const description = screen.getByLabelText('简介');
    await user.clear(description);
    await user.type(description, 'Updated intro');
    const capabilities = screen.getByLabelText('能力（用逗号分隔）');
    await user.clear(capabilities);
    await user.type(capabilities, 'review, ops');
    await user.type(screen.getByLabelText('模型（可选）'), 'deepseek-x');
    await user.selectOptions(screen.getByLabelText('可见范围'), 'organization');
    await user.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() =>
      expect(updateAgentCard).toHaveBeenCalledWith('agt_AAAAAAAAAAAAAAAAAAAAAA', {
        display_name: 'DeepSeek Code',
        description: 'Updated intro',
        capabilities: ['review', 'ops'],
        model: 'deepseek-x',
        avatar_media_id: '',
        visibility: 'organization',
      }),
    );
    expect(await screen.findByText('Updated intro')).toBeInTheDocument();
    expect(screen.getByText('组织可见')).toBeInTheDocument();
  });

  it('sets an Agent email once and shows it locked afterwards', async () => {
    const user = userEvent.setup();
    const updateAgentCard = vi.fn(async (_id: string, input: UpdateAgentCardInput) => ({
      agent: {
        ...response.agents[0],
        display_name: input.display_name,
        description: input.description,
        capabilities: input.capabilities,
        model: input.model,
        visibility: input.visibility,
        email: input.email ?? response.agents[0].email ?? '',
      },
    }));
    const api: MyAgentsApi = {
      listMyAgents: vi.fn(async () => response),
      renameAgent: vi.fn(),
      updateAgentCard,
    };
    renderCard(api);
    await screen.findByText('DeepSeek Code');
    expect(screen.getAllByText('邮箱未设置')).toHaveLength(2);

    await user.click(screen.getByRole('button', { name: '编辑 DeepSeek Code 的卡片' }));
    await user.type(screen.getByLabelText('邮箱（可选，只能设置一次）'), 'agent@example.test');
    await user.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() =>
      expect(updateAgentCard).toHaveBeenCalledWith(
        'agt_AAAAAAAAAAAAAAAAAAAAAA',
        expect.objectContaining({ email: 'agent@example.test' }),
      ),
    );
    expect(await screen.findByText('邮箱：agent@example.test')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '编辑 DeepSeek Code 的卡片' }));
    expect(screen.getByText('邮箱：agent@example.test（已设置，不可修改）')).toBeInTheDocument();
    expect(screen.queryByLabelText('邮箱（可选，只能设置一次）')).not.toBeInTheDocument();
  });
});
