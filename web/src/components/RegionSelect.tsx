import { ChevronDown, Search, X } from 'lucide-react';
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
} from 'react';
import { createPortal } from 'react-dom';
import { useI18n } from '../i18n';
import { isRegionCode, normalizeRegionValue, regionDisplayName, regionOptions } from '../utils/regionOptions';

type RegionEntry = {
  value: string;
  label: string;
  search: string;
  isCode: boolean;
};

type RegionSelectProps = {
  label: string;
  value: string;
  onChange: (next: string) => void;
  fieldClassName?: string;
  id?: string;
};

/** 面板与视口边缘的最小留白。 */
const VIEWPORT_MARGIN = 8;
/** 触发按钮与面板之间的间距。 */
const GAP = 6;
/** 面板首选最大高度；实际还受视口 40% 与可用空间限制。 */
const MAX_PANEL_HEIGHT = 320;
/** 面板最小宽度；按钮很窄时也能放下「国家名 + ISO 代码」。 */
const MIN_PANEL_WIDTH = 260;

type Placement = 'below' | 'above';

type PanelLayout = {
  placement: Placement;
  left: number;
  width: number;
  maxHeight: number;
  /** below 时使用；fixed 定位的顶部坐标。 */
  top?: number;
  /** above 时使用；fixed 定位的底部坐标。 */
  bottom?: number;
};

/**
 * 依据触发按钮的视口矩形计算 fixed 面板的位置。
 *
 * - 水平方向按按钮左边缘对齐，右侧越界时左移，再不行则夹在视口内；
 * - 垂直方向优先向下展开，下方空间不足且上方更大时翻转向上；
 * - 高度同时受 320px、视口 40% 和所在方向可用空间约束，避免越过视口边缘。
 */
export function computePanelLayout(
  triggerRect: Pick<DOMRect, 'top' | 'bottom' | 'left' | 'width'>,
  viewportWidth: number,
  viewportHeight: number,
): PanelLayout {
  const availableWidth = Math.max(viewportWidth - VIEWPORT_MARGIN * 2, 0);
  const width = Math.min(Math.max(triggerRect.width, MIN_PANEL_WIDTH), availableWidth);
  let left = triggerRect.left;
  if (left + width > viewportWidth - VIEWPORT_MARGIN) {
    left = viewportWidth - VIEWPORT_MARGIN - width;
  }
  left = Math.max(left, VIEWPORT_MARGIN);

  const spaceBelow = viewportHeight - triggerRect.bottom - GAP - VIEWPORT_MARGIN;
  const spaceAbove = triggerRect.top - GAP - VIEWPORT_MARGIN;
  const preferredHeight = Math.min(MAX_PANEL_HEIGHT, viewportHeight * 0.4);
  const placement: Placement = spaceBelow >= preferredHeight || spaceBelow >= spaceAbove ? 'below' : 'above';
  const availableHeight = placement === 'below' ? spaceBelow : spaceAbove;
  const maxHeight = Math.max(0, Math.min(preferredHeight, availableHeight));

  if (placement === 'below') {
    return { placement, left, width, maxHeight, top: triggerRect.bottom + GAP };
  }
  return {
    placement,
    left,
    width,
    maxHeight,
    bottom: viewportHeight - triggerRect.top + GAP,
  };
}

/**
 * 可搜索的国家/地区下拉。
 *
 * - 选项来自 ISO 3166-1 alpha-2 全集，展示名用 Intl.DisplayNames 本地化；
 * - 搜索同时匹配代码、中文名、英文名；
 * - 选择后存 ISO 代码；历史自由文本作为额外选项原样展示与保留；
 * - 「未设置」选项与右侧清除按钮都能清空；
 * - 面板通过 portal 挂到 document.body，用 fixed 定位脱离卡片的
 *   `overflow: hidden` 裁剪，并根据视口空间自动向上/向下展开。
 */
export function RegionSelect({ label, value, onChange, fieldClassName = '', id }: RegionSelectProps) {
  const { locale, t } = useI18n();
  const generatedId = useId();
  const fieldId = id ?? generatedId;
  const labelId = `${fieldId}-label`;
  const listId = `${fieldId}-listbox`;
  const rootRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const panelRef = useRef<HTMLDivElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);

  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [layout, setLayout] = useState<PanelLayout | null>(null);

  // 旧数据可能是「中国香港特别行政区」这类自由文本：先在展示层归一成 HK，
  // 选中后由 onChange 保存 ISO 代码，保证回显和保存值一致。
  const currentValue = normalizeRegionValue(value);
  const isLegacy = currentValue !== '' && !isRegionCode(currentValue);
  const selectedLabel = currentValue === ''
    ? t('me.profile.regionUnset')
    : isLegacy
      ? currentValue
      : regionDisplayName(currentValue, locale);

  const entries = useMemo<RegionEntry[]>(() => {
    const unsetLabel = t('me.profile.regionUnset');
    const all: RegionEntry[] = [
      { value: '', label: unsetLabel, search: `${unsetLabel} unset none`.toLowerCase(), isCode: false },
    ];
    if (isLegacy) {
      // 历史自由文本不是 ISO 代码：原样展示，且仍可被重新选中。
      all.push({ value: currentValue, label: currentValue, search: currentValue.toLowerCase(), isCode: false });
    }
    for (const option of regionOptions(locale)) {
      all.push({ value: option.code, label: option.label, search: option.search, isCode: true });
    }
    const needle = query.trim().toLowerCase();
    return needle ? all.filter((entry) => entry.search.includes(needle)) : all;
  }, [currentValue, isLegacy, locale, query, t]);

  const activeEntry = entries[activeIndex];

  const close = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    setQuery('');
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }, []);

  const updateLayout = useCallback(() => {
    const trigger = triggerRef.current;
    if (!trigger) {
      return;
    }
    const rect = trigger.getBoundingClientRect();
    // 触发按钮滚出视口后继续固定面板会显得悬空，直接关闭更符合预期。
    if (rect.bottom < 0 || rect.top > window.innerHeight) {
      close(false);
      return;
    }
    setLayout(computePanelLayout(rect, window.innerWidth, window.innerHeight));
  }, [close]);

  // 选项列表自身的滚动不影响锚点位置，忽略即可避免滚动时反复 setState。
  const handleViewportScroll = useCallback(
    (event: Event) => {
      const target = event.target;
      // window 的 scroll 事件 target 可能不是 Node（jsdom/测试环境），此时仍需重新定位。
      if (target instanceof Node && panelRef.current?.contains(target)) {
        return;
      }
      updateLayout();
    },
    [updateLayout],
  );

  useEffect(() => {
    if (!open) {
      setLayout(null);
      return;
    }
    const selectedIndex = entries.findIndex((entry) => entry.value === currentValue);
    setActiveIndex(selectedIndex >= 0 ? selectedIndex : 0);
  }, [currentValue, entries, open]);

  useEffect(() => {
    if (open) {
      searchRef.current?.focus();
    }
  }, [open]);

  // 打开时按触发按钮的真实矩形定位；resize / 任意滚动容器滚动时重新计算。
  // 用 layout effect 在绘制前完成定位，避免面板先出现在错误位置再跳动。
  useLayoutEffect(() => {
    if (!open) {
      return;
    }
    updateLayout();
    window.addEventListener('resize', updateLayout);
    window.addEventListener('scroll', handleViewportScroll, true);
    return () => {
      window.removeEventListener('resize', updateLayout);
      window.removeEventListener('scroll', handleViewportScroll, true);
    };
  }, [handleViewportScroll, open, updateLayout]);

  // 点击外部关闭。面板在 body 下，不能只判断触发器的根节点。
  useEffect(() => {
    if (!open) {
      return;
    }
    function handlePointerDown(event: MouseEvent) {
      const target = event.target as Node;
      if (panelRef.current?.contains(target) || rootRef.current?.contains(target)) {
        return;
      }
      close(false);
    }
    document.addEventListener('mousedown', handlePointerDown);
    return () => document.removeEventListener('mousedown', handlePointerDown);
  }, [close, open]);

  // Esc 在任何焦点位置都能关闭；焦点回到触发按钮。
  useEffect(() => {
    if (!open) {
      return;
    }
    function handleKeyDown(event: globalThis.KeyboardEvent) {
      if (event.key === 'Escape') {
        event.preventDefault();
        close(true);
      }
    }
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [close, open]);

  // 键盘移动后让当前选项保持在列表可视区域内。
  useEffect(() => {
    if (!open) {
      return;
    }
    const option = listRef.current?.children[activeIndex];
    if (option instanceof HTMLElement) {
      option.scrollIntoView?.({ block: 'nearest' });
    }
  }, [activeIndex, fieldId, open]);

  function select(entry: RegionEntry) {
    onChange(entry.value);
    close(true);
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (entries.length === 0) {
        return;
      }
      const delta = event.key === 'ArrowDown' ? 1 : -1;
      setActiveIndex((current) => (current + delta + entries.length) % entries.length);
      return;
    }
    if (event.key === 'Enter') {
      event.preventDefault();
      if (activeEntry) {
        select(activeEntry);
      }
    }
  }

  const panelStyle: CSSProperties | undefined = layout
    ? {
        position: 'fixed',
        left: `${layout.left}px`,
        width: `${layout.width}px`,
        maxHeight: `${layout.maxHeight}px`,
        ...(layout.placement === 'below'
          ? { top: `${layout.top ?? 0}px` }
          : { bottom: `${layout.bottom ?? 0}px` }),
      }
    : undefined;

  const panel = open ? (
    <div
      ref={panelRef}
      className={`region-field-popover region-field-popover--${layout?.placement ?? 'below'}`}
      data-placement={layout?.placement}
      style={panelStyle}
    >
      <div className="region-field-search">
        <Search aria-hidden="true" size={15} />
        <input
          ref={searchRef}
          type="search"
          value={query}
          placeholder={t('me.region.searchPlaceholder')}
          aria-label={t('me.region.searchAria')}
          aria-controls={listId}
          aria-activedescendant={activeEntry ? `${fieldId}-opt-${activeIndex}` : undefined}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={handleSearchKeyDown}
        />
      </div>
      <ul
        ref={listRef}
        id={listId}
        role="listbox"
        aria-label={t('me.region.optionsAria')}
        className="region-field-list"
      >
        {entries.length === 0 ? (
          <li className="region-field-empty" role="presentation">
            {t('me.region.noResults')}
          </li>
        ) : (
          entries.map((entry, index) => (
            <li
              key={entry.value || '__unset__'}
              id={`${fieldId}-opt-${index}`}
              role="option"
              aria-selected={entry.value === currentValue}
              className={`region-field-option${index === activeIndex ? ' is-active' : ''}`}
              onMouseDown={(event) => {
                event.preventDefault();
                select(entry);
              }}
              onMouseEnter={() => setActiveIndex(index)}
            >
              <span>{entry.label}</span>
              {entry.isCode ? (
                <span className="region-field-code" aria-hidden="true">
                  {entry.value}
                </span>
              ) : null}
            </li>
          ))
        )}
      </ul>
    </div>
  ) : null;

  return (
    <div className={['md-text-field', 'region-field', fieldClassName].filter(Boolean).join(' ')} ref={rootRef}>
      <span className="md-text-field-label" id={labelId}>
        {label}
      </span>
      <div className="region-field-body">
        <div className={`md-text-field-control region-field-control${open ? ' is-open' : ''}`}>
          <button
            ref={triggerRef}
            id={fieldId}
            type="button"
            role="combobox"
            className="region-field-trigger"
            aria-labelledby={labelId}
            aria-haspopup="listbox"
            aria-expanded={open}
            aria-controls={open ? listId : undefined}
            onClick={() => {
              setQuery('');
              if (open) {
                close(false);
              } else {
                setOpen(true);
              }
            }}
            onKeyDown={(event) => {
              if (event.key === 'ArrowDown' && !open) {
                event.preventDefault();
                setOpen(true);
              }
            }}
          >
            <span className={currentValue === '' ? 'region-field-placeholder' : undefined}>{selectedLabel}</span>
          </button>
          {currentValue !== '' ? (
            <button
              type="button"
              className="region-field-clear"
              aria-label={t('me.region.clear')}
              onClick={() => {
                setQuery('');
                onChange('');
              }}
            >
              <X aria-hidden="true" size={15} />
            </button>
          ) : null}
          <ChevronDown aria-hidden="true" size={16} className="region-field-chevron" />
        </div>
      </div>
      {panel ? createPortal(panel, document.body) : null}
    </div>
  );
}
