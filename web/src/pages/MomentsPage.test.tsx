import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { MediaApi } from '../api/media';
import type { ListMomentsData, Moment, MomentsApi } from '../api/moments';
import type { UserProfile } from '../api/user';
import { MomentsPage } from './MomentsPage';

const currentUser: UserProfile = {
  user_id: 'hum_00000000000000000000AA',
  display_name: 'Alice',
  name: 'Alice',
  gender: 'female',
  birth_date: '',
  region: '',
  avatar_url: 'https://cos.example/alice.jpg',
};

function makeMoment(overrides: Partial<Moment> = {}): Moment {
  return {
    moment_id: 'mom_0000000000000000000001',
    author: {
      user_id: 'hum_00000000000000000000BB',
      display_name: 'Bob',
      name: 'Bob',
      avatar_url: 'https://cos.example/bob.jpg',
    },
    content: '今天的晚霞很好看',
    visibility: 'friends',
    images: [{ media_id: 'med_0000000000000000000001', url: 'https://cos.example/1.jpg' }],
    like_count: 2,
    comment_count: 0,
    liked: false,
    can_delete: false,
    comments: [],
    created_at: '2026-12-07T09:00:00Z',
    updated_at: '2026-12-07T09:00:00Z',
    ...overrides,
  };
}

function makeApi(overrides: Partial<MomentsApi> = {}): MomentsApi {
  return {
    listMoments: vi.fn(async () => ({ moments: [makeMoment()], next_cursor: '', has_more: false })),
    createMoment: vi.fn(async (request) => ({
      moment: makeMoment({
        moment_id: 'mom_0000000000000000000002',
        author: { user_id: currentUser.user_id, display_name: 'Alice' },
        content: request.content,
        visibility: request.visibility,
        images: [],
        like_count: 0,
        can_delete: true,
      }),
    })),
    getMoment: vi.fn(async () => ({ moment: makeMoment() })),
    deleteMoment: vi.fn(async () => ({ deleted: true })),
    likeMoment: vi.fn(async () => ({ liked: true, like_count: 3 })),
    unlikeMoment: vi.fn(async () => ({ liked: false, like_count: 1 })),
    createComment: vi.fn(async (_momentId, content) => ({
      comment: {
        comment_id: 'mcm_0000000000000000000001',
        author: { user_id: currentUser.user_id, display_name: 'Alice' },
        content,
        created_at: '2026-12-07T09:05:00Z',
      },
      comment_count: 1,
    })),
    ...overrides,
  };
}

const mediaApi = {
  createUploadIntent: vi.fn(),
  completeUpload: vi.fn(),
  getDownloadURL: vi.fn(),
} as unknown as MediaApi;

afterEach(() => {
  vi.restoreAllMocks();
});

describe('MomentsPage', () => {
  it('renders the feed with author, content and images', async () => {
    render(<MomentsPage currentUser={currentUser} momentsApi={makeApi()} mediaApi={mediaApi} />);

    expect(await screen.findByText('Bob')).toBeInTheDocument();
    expect(screen.getByText('今天的晚霞很好看')).toBeInTheDocument();
    expect(screen.getByRole('img', { name: '动态图片 1' })).toHaveAttribute('src', 'https://cos.example/1.jpg');
    expect(screen.getByRole('button', { name: '查看图片 1' })).toBeInTheDocument();
  });

  it('shows an empty state when there are no moments', async () => {
    const api = makeApi({
      listMoments: vi.fn(async (): Promise<ListMomentsData> => ({ moments: [], next_cursor: '', has_more: false })),
    });
    render(<MomentsPage currentUser={currentUser} momentsApi={api} mediaApi={mediaApi} />);

    expect(await screen.findByText('还没有动态，发布第一条吧')).toBeInTheDocument();
  });

  it('likes and unlikes with optimistic update', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<MomentsPage currentUser={currentUser} momentsApi={api} mediaApi={mediaApi} />);

    const likeButton = await screen.findByRole('button', { name: '赞' });
    expect(likeButton).toHaveAttribute('aria-pressed', 'false');

    await user.click(likeButton);
    await waitFor(() => expect(api.likeMoment).toHaveBeenCalledWith('mom_0000000000000000000001'));
    expect(screen.getByRole('button', { name: '取消点赞' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: '取消点赞' })).toHaveTextContent('3');

    await user.click(screen.getByRole('button', { name: '取消点赞' }));
    await waitFor(() => expect(api.unlikeMoment).toHaveBeenCalled());
    expect(screen.getByRole('button', { name: '赞' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('publishes a text moment and prepends it to the feed', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<MomentsPage currentUser={currentUser} momentsApi={api} mediaApi={mediaApi} />);

    await screen.findByText('今天的晚霞很好看');
    await user.type(screen.getByLabelText('这一刻的想法…'), '  新动态  ');
    await user.click(screen.getByRole('button', { name: '发布' }));

    await waitFor(() =>
      expect(api.createMoment).toHaveBeenCalledWith({ content: '新动态', visibility: 'friends', media_ids: [] }),
    );
    expect(await screen.findByText('新动态')).toBeInTheDocument();
    expect(screen.getByText('已发布')).toBeInTheDocument();
  });

  it('adds a comment from the inline form', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<MomentsPage currentUser={currentUser} momentsApi={api} mediaApi={mediaApi} />);

    const input = await screen.findByLabelText('评论 Bob 的动态');
    await user.type(input, '真好看');
    await user.click(screen.getByRole('button', { name: '发送评论' }));

    await waitFor(() => expect(api.createComment).toHaveBeenCalledWith('mom_0000000000000000000001', '真好看'));
    expect(await screen.findByText('真好看')).toBeInTheDocument();
  });

  it('deletes your own moment after confirmation', async () => {
    const user = userEvent.setup();
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    const api = makeApi({
      listMoments: vi.fn(async () => ({
        moments: [makeMoment({ can_delete: true, author: { user_id: currentUser.user_id, display_name: 'Alice' } })],
        next_cursor: '',
        has_more: false,
      })),
    });
    render(<MomentsPage currentUser={currentUser} momentsApi={api} mediaApi={mediaApi} />);

    await screen.findByText('今天的晚霞很好看');
    await user.click(screen.getByRole('button', { name: '删除这条动态' }));

    await waitFor(() => expect(api.deleteMoment).toHaveBeenCalledWith('mom_0000000000000000000001'));
    expect(screen.queryByText('今天的晚霞很好看')).not.toBeInTheDocument();
  });

  it('does not show the delete entry for other authors', async () => {
    render(<MomentsPage currentUser={currentUser} momentsApi={makeApi()} mediaApi={mediaApi} />);

    await screen.findByText('今天的晚霞很好看');
    expect(screen.queryByRole('button', { name: '删除这条动态' })).not.toBeInTheDocument();
  });
});
