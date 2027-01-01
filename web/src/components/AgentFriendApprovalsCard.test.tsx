import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { AgentApprovalsApi } from '../api/agentApprovals';
import { I18nProvider } from '../i18n';
import { AgentFriendApprovalsCard } from './AgentFriendApprovalsCard';

function makeApi(overrides: Partial<AgentApprovalsApi> = {}): AgentApprovalsApi {
  return {
    listAgentFriendRequests: vi.fn(async () => ({
      requests: [
        {
          target_agent_id: 'agt_BBBBBBBBBBBBBBBBBBBBBB',
          target_display_name: 'My Agent',
          requester_agent_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
          requester_display_name: 'Peer Agent',
          requester_description: 'Helps with code',
        },
      ],
    })),
    approveAgentFriendRequest: vi.fn(async () => ({
      status: 'accepted',
      target_agent_id: 'agt_BBBBBBBBBBBBBBBBBBBBBB',
      requester_agent_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
    })),
    rejectAgentFriendRequest: vi.fn(async () => ({
      status: 'rejected',
      target_agent_id: 'agt_BBBBBBBBBBBBBBBBBBBBBB',
      requester_agent_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
    })),
    ...overrides,
  };
}

function renderCard(api: AgentApprovalsApi) {
  return render(
    <I18nProvider>
      <AgentFriendApprovalsCard api={api} />
    </I18nProvider>,
  );
}

describe('AgentFriendApprovalsCard', () => {
  it('lists pending cross-owner Agent friend requests and approves one', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    renderCard(api);

    expect(screen.getByRole('region', { name: 'Agent 好友审批' })).toBeInTheDocument();
    expect(await screen.findByText('Peer Agent 想添加 My Agent 为好友')).toBeInTheDocument();
    expect(screen.getByText('Helps with code')).toBeInTheDocument();
    expect(screen.queryByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).not.toBeInTheDocument();
    expect(screen.queryByText('agt_BBBBBBBBBBBBBBBBBBBBBB')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '批准 Peer Agent 添加 My Agent' }));
    await waitFor(() =>
      expect(api.approveAgentFriendRequest).toHaveBeenCalledWith(
        'agt_BBBBBBBBBBBBBBBBBBBBBB',
        'agt_AAAAAAAAAAAAAAAAAAAAAA',
      ),
    );
    expect(await screen.findByText('已批准该好友请求')).toBeInTheDocument();
    expect(screen.queryByText('Peer Agent 想添加 My Agent 为好友')).not.toBeInTheDocument();
  });

  it('shows both agent IDs only in the request details', async () => {
    const user = userEvent.setup();
    renderCard(makeApi());

    await screen.findByText('Peer Agent 想添加 My Agent 为好友');
    expect(screen.queryByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).not.toBeInTheDocument();
    expect(screen.queryByText('agt_BBBBBBBBBBBBBBBBBBBBBB')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '查看 Peer Agent 与 My Agent 的请求详情' }));
    const dialog = await screen.findByRole('dialog', { name: '好友请求详情' });
    expect(within(dialog).getByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).toBeInTheDocument();
    expect(within(dialog).getByText('agt_BBBBBBBBBBBBBBBBBBBBBB')).toBeInTheDocument();
  });

  it('uses an unnamed label instead of an agent ID when display names are missing', async () => {
    const api = makeApi({
      listAgentFriendRequests: vi.fn(async () => ({
        requests: [
          {
            target_agent_id: 'agt_BBBBBBBBBBBBBBBBBBBBBB',
            requester_agent_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
          },
        ],
      })),
    });
    renderCard(api);

    expect(await screen.findByText('未命名 Agent 想添加 未命名 Agent 为好友')).toBeInTheDocument();
    expect(screen.queryByText('agt_AAAAAAAAAAAAAAAAAAAAAA')).not.toBeInTheDocument();
    expect(screen.queryByText('agt_BBBBBBBBBBBBBBBBBBBBBB')).not.toBeInTheDocument();
  });

  it('rejects and surfaces backend errors', async () => {
    const user = userEvent.setup();
    const api = makeApi({
      rejectAgentFriendRequest: vi.fn(async () => {
        throw new Error('nope');
      }),
    });
    renderCard(api);
    await screen.findByText('Peer Agent 想添加 My Agent 为好友');
    await user.click(screen.getByRole('button', { name: '拒绝 Peer Agent 添加 My Agent' }));
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    expect(screen.getByText('Peer Agent 想添加 My Agent 为好友')).toBeInTheDocument();
  });

  it('shows a concise empty state without the long helper copy', async () => {
    renderCard(makeApi({ listAgentFriendRequests: vi.fn(async () => ({ requests: [] })) }));
    expect(await screen.findByText('暂无待审批')).toBeInTheDocument();
    expect(screen.queryByText('其他所有者名下的 Agent 向你的 Agent 发起好友请求时，需要你批准后才会成为好友并可私聊。')).not.toBeInTheDocument();
  });

  it('keeps the shared card layout and a distinct friend-approval icon', () => {
    const { container } = renderCard(makeApi({ listAgentFriendRequests: vi.fn(async () => ({ requests: [] })) }));
    const card = screen.getByRole('region', { name: 'Agent 好友审批' });
    expect(card).toHaveClass('me-card');
    expect(container.querySelector('.me-card-icon .lucide-user-check')).toBeInTheDocument();
    expect(container.querySelector('.lucide-shield-check')).not.toBeInTheDocument();
  });
});
