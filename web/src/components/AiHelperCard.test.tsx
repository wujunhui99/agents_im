import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContactsApi, Friendship } from '../api/contacts';
import { I18nProvider } from '../i18n';
import { AiHelperCard } from './AiHelperCard';

const mocks = vi.hoisted(() => ({ fetchFeatureFlags: vi.fn() }));

vi.mock('../api/features', () => ({
  fetchFeatureFlags: mocks.fetchFeatureFlags,
}));

const HELPER_ID = 'agt_38OJVllDgu5zU3i9QOmjYO';

function friendship(overrides: Partial<Friendship> = {}): Friendship {
  return {
    user_id: 'hum_test',
    friend_id: HELPER_ID,
    status: 'accepted',
    is_friend: true,
    created_at: '2026-12-11T00:00:00Z',
    updated_at: '2026-12-11T00:00:00Z',
    ...overrides,
  };
}

function createApi(overrides: Partial<ContactsApi> = {}): ContactsApi {
  return {
    listFriends: vi.fn(async () => ({ friends: [] })),
    listFriendRequests: vi.fn(async () => ({ incoming: [], outgoing: [] })),
    addFriend: vi.fn(async () => ({ friendship: friendship({ status: 'pending', is_friend: false }), created: true })),
    deleteFriend: vi.fn(),
    acceptFriendRequest: vi.fn(),
    rejectFriendRequest: vi.fn(),
    ...overrides,
  };
}

function renderCard(api: ContactsApi, onOpenContacts = vi.fn()) {
  const view = render(
    <I18nProvider initialLocale="zh-CN" storage={null}>
      <AiHelperCard contactsApi={api} onOpenContacts={onOpenContacts} />
    </I18nProvider>,
  );
  return { ...view, onOpenContacts };
}

/** With fake timers, let resolved promises and the effects they trigger flush. */
async function settle() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
  });
}

beforeEach(() => {
  mocks.fetchFeatureFlags.mockReset().mockResolvedValue({
    payments_enabled: false,
    ai_helper_enabled: true,
    ai_helper_public_id: HELPER_ID,
    ai_helper_name: 'Echo',
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe('AiHelperCard', () => {
  it('stays hidden when the deployment flag is off', async () => {
    mocks.fetchFeatureFlags.mockResolvedValue({
      payments_enabled: false,
      ai_helper_enabled: false,
      ai_helper_public_id: HELPER_ID,
    });
    const api = createApi();
    const { container } = renderCard(api);

    await waitFor(() => expect(mocks.fetchFeatureFlags).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(container).toBeEmptyDOMElement());
    expect(api.listFriends).not.toHaveBeenCalled();
  });

  it('requests the deployment flag instead of using the 12h cache', async () => {
    const api = createApi();
    renderCard(api);

    await waitFor(() => expect(mocks.fetchFeatureFlags).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole('heading', { name: 'Echo' })).toBeInTheDocument();
    expect(screen.getByText('AI 助手')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '添加 AI 助手' })).toBeInTheDocument();
  });

  it('keeps the global name Echo and localizes only the role subtitle', async () => {
    render(
      <I18nProvider initialLocale="en-US" storage={null}>
        <AiHelperCard contactsApi={createApi()} onOpenContacts={vi.fn()} />
      </I18nProvider>,
    );

    expect(await screen.findByRole('heading', { name: 'Echo' })).toBeInTheDocument();
    expect(screen.getByText('AI assistant')).toBeInTheDocument();
  });

  it('adds the configured helper id through the normal friend flow', async () => {
    const api = createApi();
    renderCard(api);

    const addButton = await screen.findByRole('button', { name: '添加 AI 助手' });
    fireEvent.click(addButton);

    await waitFor(() => expect(api.addFriend).toHaveBeenCalledWith(HELPER_ID));
    expect(await screen.findByText('等待 AI 助手确认')).toBeInTheDocument();
  });

  it('jumps to Contacts immediately when the add response is already accepted', async () => {
    const api = createApi({
      addFriend: vi.fn(async () => ({ friendship: friendship(), created: true })),
    });
    const { onOpenContacts } = renderCard(api);

    fireEvent.click(await screen.findByRole('button', { name: '添加 AI 助手' }));

    await waitFor(() => expect(onOpenContacts).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('已添加为好友，可在联系人中找到')).toBeInTheDocument();
  });

  it('polls until accepted and opens Contacts exactly once', async () => {
    vi.useFakeTimers();
    const accepted = friendship();
    const listFriends = vi
      .fn<ContactsApi['listFriends']>()
      .mockResolvedValueOnce({ friends: [] })
      .mockResolvedValue({ friends: [accepted] });
    const addFriend = vi.fn(async () => ({
      friendship: friendship({ status: 'pending', is_friend: false }),
      created: true,
    }));
    const api = createApi({ listFriends, addFriend });
    const { onOpenContacts } = renderCard(api);

    await settle();
    fireEvent.click(screen.getByRole('button', { name: '添加 AI 助手' }));
    await settle();
    expect(screen.getByText('等待 AI 助手确认')).toBeInTheDocument();
    expect(onOpenContacts).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(onOpenContacts).toHaveBeenCalledTimes(1);
    expect(screen.getByText('已添加为好友，可在联系人中找到')).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(onOpenContacts).toHaveBeenCalledTimes(1);
  });

  it('shows an actionable retry state when adding fails, then retries', async () => {
    const addFriend = vi
      .fn()
      .mockRejectedValueOnce(new Error('gateway unavailable'))
      .mockResolvedValueOnce({ friendship: friendship({ status: 'pending', is_friend: false }), created: true });
    const api = createApi({ addFriend });
    renderCard(api);

    fireEvent.click(await screen.findByRole('button', { name: '添加 AI 助手' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('添加 AI 助手失败');
    expect(alert).toHaveTextContent('gateway unavailable');
    const retry = screen.getByRole('button', { name: '重试添加' });
    expect(retry).toBeEnabled();

    fireEvent.click(retry);
    await waitFor(() => expect(addFriend).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('等待 AI 助手确认')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows Open Contacts for an existing friend without adding again', async () => {
    const api = createApi({
      listFriends: vi.fn(async () => ({ friends: [friendship()] })),
    });
    const { onOpenContacts } = renderCard(api);

    expect(await screen.findByText('已添加为好友，可在联系人中找到')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '添加 AI 助手' })).not.toBeInTheDocument();
    expect(onOpenContacts).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '去联系人' }));
    expect(onOpenContacts).toHaveBeenCalledTimes(1);
    expect(api.addFriend).not.toHaveBeenCalled();
  });

  it('stops polling and never redirects after unmount', async () => {
    vi.useFakeTimers();
    const listFriends = vi.fn<ContactsApi['listFriends']>(async () => ({ friends: [] }));
    const api = createApi({ listFriends });
    const { unmount } = renderCard(api);

    await settle();
    fireEvent.click(screen.getByRole('button', { name: '添加 AI 助手' }));
    await settle();
    expect(listFriends).toHaveBeenCalledTimes(1);

    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(listFriends).toHaveBeenCalledTimes(1);
  });

  it('stops at the 30s cap and lets the user check again', async () => {
    vi.useFakeTimers();
    const accepted = friendship();
    let accept = false;
    const listFriends = vi.fn<ContactsApi['listFriends']>(async () => ({
      friends: accept ? [accepted] : [],
    }));
    const listFriendRequests = vi.fn(async () => ({
      incoming: [],
      outgoing: [friendship({ user_id: 'hum_test', friend_id: HELPER_ID, status: 'pending', is_friend: false })],
    }));
    const api = createApi({ listFriends, listFriendRequests });
    const { onOpenContacts } = renderCard(api);

    await settle();
    expect(screen.getByText('等待 AI 助手确认')).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(screen.getByText('仍未收到确认，可稍后重新检查')).toBeInTheDocument();

    accept = true;
    fireEvent.click(screen.getByRole('button', { name: '重新检查' }));
    await settle();
    expect(onOpenContacts).toHaveBeenCalledTimes(1);
  });

  it('rechecks when Me becomes visible and returns to not-added after unfriending', async () => {
    window.history.replaceState({}, '', '/me');
    const listFriends = vi
      .fn<ContactsApi['listFriends']>()
      .mockResolvedValueOnce({ friends: [friendship()] })
      .mockResolvedValue({ friends: [] });
    const api = createApi({ listFriends });
    renderCard(api);

    expect(await screen.findByText('已添加为好友，可在联系人中找到')).toBeInTheDocument();

    await act(async () => {
      window.dispatchEvent(new PopStateEvent('popstate'));
    });

    expect(await screen.findByRole('button', { name: '添加 AI 助手' })).toBeInTheDocument();
    expect(screen.getByText('还未添加为好友')).toBeInTheDocument();
  });
});
