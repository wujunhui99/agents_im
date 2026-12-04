import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../i18n';
import { RegionSelect, computePanelLayout } from './RegionSelect';

function renderSelect(value = '') {
  const onChange = vi.fn();
  const result = render(
    <I18nProvider>
      <RegionSelect label="国家或地区" value={value} onChange={onChange} />
    </I18nProvider>,
  );
  return { ...result, onChange };
}

function getTrigger() {
  return screen.getByRole('combobox', { name: '国家或地区' });
}

function getPopover(): HTMLElement {
  const popover = document.body.querySelector<HTMLElement>('.region-field-popover');
  if (!popover) {
    throw new Error('region popover was not rendered');
  }
  return popover;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('RegionSelect popover portal', () => {
  it('renders the listbox in a fixed-position portal on document.body instead of the clipped card', async () => {
    const user = userEvent.setup();
    const { container } = renderSelect();
    const card = container.firstElementChild as HTMLElement;
    card.style.overflow = 'hidden';

    const trigger = getTrigger();
    await user.click(trigger);

    const listbox = screen.getByRole('listbox', { name: '国家或地区选项' });
    const popover = getPopover();

    // 关键回归：面板不再是卡片内的绝对定位子节点，而是 body 下的 fixed 浮层。
    expect(card.contains(popover)).toBe(false);
    expect(popover.parentElement).toBe(document.body);
    expect(popover.style.position).toBe('fixed');
    expect(popover.contains(listbox)).toBe(true);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(trigger).toHaveAttribute('aria-controls', listbox.id);
  });

  it('closes when clicking outside the trigger and the portal panel', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();

    await user.click(trigger);
    expect(screen.getByRole('listbox')).toBeInTheDocument();

    fireEvent.mouseDown(document.body);

    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('keeps the panel open when clicking inside it (search field and options)', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();

    await user.click(trigger);
    const search = screen.getByLabelText('搜索国家或地区');
    await user.click(search);
    expect(screen.getByRole('listbox')).toBeInTheDocument();

    fireEvent.mouseDown(search);
    expect(screen.getByRole('listbox')).toBeInTheDocument();
  });

  it('supports ArrowDown/ArrowUp/Enter keyboard selection from the search field', async () => {
    const user = userEvent.setup();
    const { onChange } = renderSelect();
    const trigger = getTrigger();

    await user.click(trigger);
    const search = screen.getByLabelText('搜索国家或地区');

    await user.keyboard('{ArrowDown}');
    const activeId = search.getAttribute('aria-activedescendant');
    expect(activeId).toBeTruthy();
    const activeOption = document.getElementById(activeId as string);
    expect(activeOption).toHaveClass('is-active');
    const selectedCode = activeOption?.querySelector('.region-field-code')?.textContent;

    await user.keyboard('{Enter}');

    expect(onChange).toHaveBeenCalledWith(selectedCode);
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it('closes on Escape and returns focus to the trigger', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();

    await user.click(trigger);
    expect(screen.getByRole('listbox')).toBeInTheDocument();

    await user.keyboard('{Escape}');

    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('filters options through the portaled search field and selects the match', async () => {
    const user = userEvent.setup();
    const { onChange } = renderSelect();
    const trigger = getTrigger();

    await user.click(trigger);
    const search = screen.getByLabelText('搜索国家或地区');
    await user.type(search, '南极');

    expect(screen.getByRole('option', { name: /南极洲/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /中国/ })).not.toBeInTheDocument();

    await user.keyboard('{Enter}');
    expect(onChange).toHaveBeenCalledWith('AQ');
  });
});

describe('RegionSelect viewport-aware placement', () => {
  it('flips above the trigger when there is not enough room below', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();
    vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue({
      x: 40,
      y: 600,
      top: 600,
      bottom: 640,
      left: 40,
      right: 240,
      width: 200,
      height: 40,
      toJSON: () => ({}),
    } as DOMRect);

    await user.click(trigger);
    const popover = getPopover();

    expect(popover).toHaveAttribute('data-placement', 'above');
    expect(popover.style.bottom).toBe(`${window.innerHeight - 600 + 6}px`);
    expect(popover.style.top).toBe('');
    // 不越过视口顶部：max-height 受上方可用空间约束。
    expect(Number.parseFloat(popover.style.maxHeight)).toBeLessThanOrEqual(window.innerHeight * 0.4);
  });

  it('opens below when there is enough space and never exceeds the 320px cap', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();
    vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue({
      x: 40,
      y: 100,
      top: 100,
      bottom: 140,
      left: 40,
      right: 240,
      width: 200,
      height: 40,
      toJSON: () => ({}),
    } as DOMRect);

    await user.click(trigger);
    const popover = getPopover();

    expect(popover).toHaveAttribute('data-placement', 'below');
    expect(popover.style.top).toBe('146px');
    expect(popover.style.bottom).toBe('');
    expect(Number.parseFloat(popover.style.maxHeight)).toBeLessThanOrEqual(320);
  });

  it('repositions on resize', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();
    const rect = {
      x: 40,
      y: 100,
      top: 100,
      bottom: 140,
      left: 40,
      right: 240,
      width: 200,
      height: 40,
      toJSON: () => ({}),
    } as DOMRect;
    const spy = vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue(rect);

    await user.click(trigger);
    expect(getPopover()).toHaveAttribute('data-placement', 'below');

    spy.mockReturnValue({ ...rect, top: 700, bottom: 740, y: 700 });
    fireEvent(window, new Event('resize'));

    expect(getPopover()).toHaveAttribute('data-placement', 'above');
  });

  it('closes when the trigger scrolls out of the viewport', async () => {
    const user = userEvent.setup();
    renderSelect();
    const trigger = getTrigger();
    const rect = {
      x: 40,
      y: 100,
      top: 100,
      bottom: 140,
      left: 40,
      right: 240,
      width: 200,
      height: 40,
      toJSON: () => ({}),
    } as DOMRect;
    const spy = vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue(rect);

    // 先正常打开，再让触发按钮滚出视口。
    await user.click(trigger);
    expect(screen.getByRole('listbox')).toBeInTheDocument();

    spy.mockReturnValue({
      ...rect,
      y: window.innerHeight + 40,
      top: window.innerHeight + 40,
      bottom: window.innerHeight + 80,
    });
    fireEvent.scroll(window);

    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
  });
});

describe('computePanelLayout', () => {
  it('clamps a narrow trigger to the readable minimum width inside the viewport', () => {
    const layout = computePanelLayout({ top: 10, bottom: 50, left: 300, width: 100 }, 390, 844);

    expect(layout.width).toBe(260);
    expect(layout.left).toBe(122);
    expect(layout.placement).toBe('below');
  });

  it('flips up and pins the panel bottom above the trigger when space below is short', () => {
    const layout = computePanelLayout({ top: 700, bottom: 740, left: 40, width: 300 }, 390, 844);

    expect(layout.placement).toBe('above');
    expect(layout.bottom).toBe(844 - 700 + 6);
    expect(layout.top).toBeUndefined();
    expect(layout.maxHeight).toBeLessThanOrEqual(844 * 0.4);
  });

  it('caps the panel height at 320px on tall viewports', () => {
    const layout = computePanelLayout({ top: 10, bottom: 50, left: 40, width: 300 }, 1440, 900);

    expect(layout.placement).toBe('below');
    expect(layout.maxHeight).toBe(320);
  });
});
