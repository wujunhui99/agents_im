import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { UserProfile } from '../api/user';
import { I18nProvider } from '../i18n';
import { MePage } from './MePage';

// MePage 的 Credit 行由支付 feature flag 控制；该文件验证资料编辑，默认关闭，
// 支付卡片的渲染与交互由 CreditTopUpCard.test.tsx 覆盖。
vi.mock('../api/features', () => ({
  // 这些用例只验证资料编辑；让 flag 请求保持 pending，Credit 卡片不会挂载，
  // 也避免异步 setState 在同步断言之后触发 act 警告。
  fetchFeatureFlags: () => new Promise(() => {}),
  readCachedFeatureFlags: () => null,
  cacheFeatureFlags: () => {},
}));

const profile: UserProfile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice Chen',
  name: 'Alice Chen',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
  account_type: 'user',
  avatar_media_id: 'med_avatar_1',
  avatar_url: 'https://storage.test/avatar/alice.png',
  avatar_url_expires_at: 1777550400000,
};

describe('MePage', () => {
  it('shows profile labels without exposing the internal user id', () => {
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    expect(screen.queryByRole('region', { name: '个人资料详情' })).not.toBeInTheDocument();
    expect(screen.queryByText('user_id')).not.toBeInTheDocument();
    expect(screen.queryByText('1001')).not.toBeInTheDocument();
    expect(screen.getByText('邮箱：alice@example.test')).toBeInTheDocument();
    expect(screen.getByText('国家或地区：Shanghai')).toBeInTheDocument();
  });

  it('keeps Me-scoped menu entries and marks placeholder entries as coming soon except feedback', () => {
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    expect(screen.queryByText('服务')).not.toBeInTheDocument();
    expect(screen.getByText('收藏')).toBeInTheDocument();
    expect(screen.getByText('设置')).toBeInTheDocument();
    expect(screen.getAllByText('即将上线')).toHaveLength(2);
    expect(screen.getByText('反馈')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /反馈.*即将上线/ })).not.toBeInTheDocument();
    expect(screen.queryByText('朋友动态')).not.toBeInTheDocument();
  });

  it('renders feedback as a compact list row without an inline form', () => {
    const onOpenFeedback = vi.fn();

    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} onOpenFeedback={onOpenFeedback} />);

    const feedbackButton = screen.getByRole('button', { name: '反馈' });
    expect(feedbackButton).toHaveClass('md-list-item');
    expect(screen.queryByRole('region', { name: '意见反馈表单' })).not.toBeInTheDocument();

    feedbackButton.click();
    expect(onOpenFeedback).toHaveBeenCalledTimes(1);
  });

  it('renders the current avatar image and uploads a selected replacement', async () => {
    const user = userEvent.setup();
    const updatedProfile = {
      ...profile,
      avatar_media_id: 'med_avatar_2',
      avatar_url: 'https://storage.test/avatar/alice-new.png',
      avatar_url_expires_at: 1777554000000,
    };
    const onUploadAvatar = vi.fn(async () => updatedProfile);
    const onAvatarUpdated = vi.fn();

    render(
      <MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={onUploadAvatar} onAvatarUpdated={onAvatarUpdated} />,
    );

    expect(screen.getByRole('img', { name: 'Alice Chen 头像' })).toHaveAttribute('src', profile.avatar_url);

    const avatarFile = new File([new Uint8Array(1024)], 'avatar.jpg', { type: 'image/jpeg' });
    await user.upload(screen.getByLabelText('上传头像'), avatarFile);

    await waitFor(() => expect(onUploadAvatar).toHaveBeenCalledWith(avatarFile));
    expect(onAvatarUpdated).toHaveBeenCalledWith(updatedProfile);
    expect(await screen.findByRole('status')).toHaveTextContent('头像已更新');
  });

  it('shows a Chinese error when avatar upload fails', async () => {
    const user = userEvent.setup();
    const onUploadAvatar = vi.fn(async () => {
      throw new Error('object storage unavailable');
    });

    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={onUploadAvatar} />);

    await user.upload(screen.getByLabelText('上传头像'), new File([new Uint8Array(1024)], 'avatar.jpg', { type: 'image/jpeg' }));

    const status = await screen.findByRole('status');
    expect(status).toHaveTextContent('头像上传失败');
    expect(status).toHaveTextContent('object storage unavailable');
  });



  it('shows a friendly placeholder instead of a dangling region label', () => {
    render(
      <MePage
        profile={{ ...profile, region: '' }}
        onUpdateProfile={vi.fn()}
        onUploadAvatar={vi.fn()}
      />,
    );

    expect(screen.getByText('国家或地区：未设置')).toBeInTheDocument();
  });

  it('exposes a visible 更多 section with an explicit collapse/expand control', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    expect(screen.getByRole('heading', { name: '更多' })).toBeInTheDocument();
    const toggle = screen.getByRole('button', { name: '收起' });
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    await user.click(toggle);
    expect(screen.getByRole('button', { name: '展开' })).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('收藏')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '展开' }));
    expect(screen.getByText('收藏')).toBeInTheDocument();
  });
});

function birthdayText(date: Date) {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  return `${year}/${month}/${day}`;
}

function tomorrowBirthday() {
  const tomorrow = new Date();
  tomorrow.setDate(tomorrow.getDate() + 1);
  return birthdayText(tomorrow);
}

async function openEdit(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: '编辑个人资料' }));
}

describe('MePage gender select', () => {
  it('renders 男 / 女 / 保密 with 保密 as the default and no 其他 option', async () => {
    const user = userEvent.setup();
    render(
      <MePage
        profile={{ ...profile, gender: '' }}
        onUpdateProfile={vi.fn()}
        onUploadAvatar={vi.fn()}
      />,
    );

    await openEdit(user);

    const select = screen.getByLabelText('性别');
    expect(select.tagName).toBe('SELECT');
    expect(select).toHaveValue('unknown');
    expect(select).toHaveDisplayValue('保密');
    expect(
      Array.from(select.querySelectorAll('option')).map((option) => [option.value, option.textContent]),
    ).toEqual([
      ['male', '男'],
      ['female', '女'],
      ['unknown', '保密'],
    ]);
    expect(screen.queryByRole('option', { name: '其他' })).not.toBeInTheDocument();
  });

  it('shows historical other data as 保密 and saves it as unknown', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(
      <MePage
        profile={{ ...profile, gender: 'other' }}
        onUpdateProfile={onUpdateProfile}
        onUploadAvatar={vi.fn()}
      />,
    );

    await openEdit(user);

    const select = screen.getByLabelText('性别');
    expect(select).toHaveValue('unknown');
    expect(select).toHaveDisplayValue('保密');
    expect(screen.queryByText('其他')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ gender: 'unknown' }));
  });

  it('saves the selected male / female code', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.selectOptions(screen.getByLabelText('性别'), 'male');
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ gender: 'male' }));
  });
});

describe('MePage birthday input', () => {
  it('uses a controllable yyyy/mm/dd text input instead of type=date', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);

    const input = screen.getByLabelText('生日');
    expect(input).toHaveAttribute('type', 'text');
    expect(input).toHaveAttribute('inputmode', 'numeric');
    expect(input).toHaveAttribute('maxlength', '10');
    expect(input).toHaveAttribute('placeholder', 'yyyy/mm/dd');
    expect(input).toHaveValue('1996/05/02');
  });

  it.each(['2020/01/02', '2020-01-02'])('accepts %s and saves it as YYYY-MM-DD', async (value) => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, value);
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ birth_date: '2020-01-02' }));
  });

  it('rejects an impossible date before saving', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, '2020/02/30');
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(screen.getByRole('alert')).toHaveTextContent('请输入真实存在的日期');
    expect(onUpdateProfile).not.toHaveBeenCalled();
  });

  it('rejects a future date before saving', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, tomorrowBirthday());
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(screen.getByRole('alert')).toHaveTextContent('生日不能晚于今天');
    expect(onUpdateProfile).not.toHaveBeenCalled();
  });

  it('clears the birthday by submitting an empty input', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.clear(screen.getByLabelText('生日'));
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ birth_date: '' }));
  });

  it('normalizes dash input to yyyy/mm/dd on blur', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, '2020-01-02');
    await user.tab();

    expect(input).toHaveValue('2020/01/02');
  });

  it.each([
    ['1999', '1999/'],
    ['199911', '1999/11/'],
    ['1999112', '1999/11/2'],
  ])('auto-formats %s to %s while typing', async (typed, expected) => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, typed);

    expect(input).toHaveValue(expected);
  });

  it('saves the auto-formatted birthday as YYYY-MM-DD', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, '1999112');
    expect(input).toHaveValue('1999/11/2');

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ birth_date: '1999-11-02' }));
  });

  it('formats pasted dash and compact dates', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.click(input);
    await user.paste('1999-11-2');

    expect(input).toHaveValue('1999/11/2');
  });

  it('lets Backspace delete the auto-inserted slash without getting stuck', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    const input = screen.getByLabelText('生日');
    await user.clear(input);
    await user.type(input, '1999');
    expect(input).toHaveValue('1999/');

    await user.type(input, '{backspace}');
    expect(input).toHaveValue('1999');

    await user.type(input, '{backspace}');
    expect(input).toHaveValue('199');
  });
});

describe('MePage country or region select', () => {
  it('shows the current region and keeps historical free text untouched on save', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    expect(screen.getByText('国家或地区：Shanghai')).toBeInTheDocument();
    await openEdit(user);

    const combobox = screen.getByRole('combobox', { name: '国家或地区' });
    expect(combobox).toHaveTextContent('Shanghai');

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ region: 'Shanghai' }));
  });

  it('lists the full ISO set including Antarctica and offers the legacy value', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.click(screen.getByRole('combobox', { name: '国家或地区' }));

    const listbox = screen.getByRole('listbox', { name: '国家或地区选项' });
    const options = within(listbox).getAllByRole('option');
    expect(options.length).toBeGreaterThanOrEqual(250);
    expect(within(listbox).getByRole('option', { name: '南极洲' })).toBeInTheDocument();
    expect(within(listbox).getByRole('option', { name: 'Shanghai' })).toBeInTheDocument();
    expect(within(listbox).getByRole('option', { name: '未设置' })).toBeInTheDocument();
  });

  it('searches by Chinese name, English name and ISO code', async () => {
    const user = userEvent.setup();
    render(<MePage profile={profile} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.click(screen.getByRole('combobox', { name: '国家或地区' }));
    const search = screen.getByLabelText('搜索国家或地区');

    await user.type(search, '南极');
    expect(screen.getByRole('option', { name: '南极洲' })).toBeInTheDocument();

    await user.clear(search);
    await user.type(search, 'Antarctica');
    expect(screen.getByRole('option', { name: '南极洲' })).toBeInTheDocument();

    await user.clear(search);
    await user.type(search, 'jp');
    expect(screen.getByRole('option', { name: '日本' })).toBeInTheDocument();
  });

  it('saves the selected ISO code', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.click(screen.getByRole('combobox', { name: '国家或地区' }));
    await user.type(screen.getByLabelText('搜索国家或地区'), '中国');
    await user.click(screen.getByRole('option', { name: '中国' }));

    expect(screen.getByRole('combobox', { name: '国家或地区' })).toHaveTextContent('中国');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ region: 'CN' }));
  });

  it('saves Antarctica as AQ', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.click(screen.getByRole('combobox', { name: '国家或地区' }));
    await user.type(screen.getByLabelText('搜索国家或地区'), '南极洲');
    await user.click(screen.getByRole('option', { name: '南极洲' }));
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ region: 'AQ' }));
  });

  it('clears the region through the clear control', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(<MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />);

    await openEdit(user);
    await user.click(screen.getByLabelText('清除国家或地区'));
    expect(screen.getByRole('combobox', { name: '国家或地区' })).toHaveTextContent('未设置');

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ region: '' }));
  });

  it('shows Hong Kong with the product copy for ISO and legacy values', () => {
    const { rerender } = render(
      <MePage profile={{ ...profile, region: 'HK' }} onUpdateProfile={vi.fn()} onUploadAvatar={vi.fn()} />,
    );
    expect(screen.getByText('国家或地区：中国香港')).toBeInTheDocument();

    rerender(
      <MePage
        profile={{ ...profile, region: '中国香港特别行政区' }}
        onUpdateProfile={vi.fn()}
        onUploadAvatar={vi.fn()}
      />,
    );
    expect(screen.getByText('国家或地区：中国香港')).toBeInTheDocument();
    expect(screen.queryByText(/中国香港特别行政区/)).not.toBeInTheDocument();
  });

  it('selects Hong Kong from the dropdown, displays 中国香港 and saves HK', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(
      <MePage
        profile={{ ...profile, region: '中国香港特别行政区' }}
        onUpdateProfile={onUpdateProfile}
        onUploadAvatar={vi.fn()}
      />,
    );

    await openEdit(user);
    const combobox = screen.getByRole('combobox', { name: '国家或地区' });
    expect(combobox).toHaveTextContent('中国香港');

    await user.click(combobox);
    await user.type(screen.getByLabelText('搜索国家或地区'), '香港');
    await user.click(screen.getByRole('option', { name: '中国香港' }));

    expect(combobox).toHaveTextContent('中国香港');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(onUpdateProfile).toHaveBeenCalledWith(expect.objectContaining({ region: 'HK' }));
  });

  it('localizes the label, options and errors in English', async () => {
    const user = userEvent.setup();
    const onUpdateProfile = vi.fn(async () => {});
    render(
      <I18nProvider initialLocale="en-US" storage={null}>
        <MePage profile={profile} onUpdateProfile={onUpdateProfile} onUploadAvatar={vi.fn()} />
      </I18nProvider>,
    );

    expect(screen.getByText('Country or region: Shanghai')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Edit profile' }));

    const gender = screen.getByLabelText('Gender');
    expect(within(gender).getAllByRole('option').map((option) => option.textContent)).toEqual([
      'Male',
      'Female',
      'Prefer not to say',
    ]);
    expect(gender).toHaveDisplayValue('Female');

    const birthday = screen.getByLabelText('Birth date');
    expect(birthday).toHaveAttribute('placeholder', 'yyyy/mm/dd');

    await user.clear(birthday);
    await user.type(birthday, '2020/02/30');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a real date');

    await user.click(screen.getByRole('combobox', { name: 'Country or region' }));
    await user.type(screen.getByLabelText('Search country or region'), 'Antarctica');
    expect(screen.getByRole('option', { name: 'Antarctica' })).toBeInTheDocument();
  });
});
