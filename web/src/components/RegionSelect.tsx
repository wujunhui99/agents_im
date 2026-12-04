import { ChevronDown, Search, X } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { useI18n } from '../i18n';
import { isRegionCode, regionDisplayName, regionOptions } from '../utils/regionOptions';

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

/**
 * 可搜索的国家/地区下拉。
 *
 * - 选项来自 ISO 3166-1 alpha-2 全集，展示名用 Intl.DisplayNames 本地化；
 * - 搜索同时匹配代码、中文名、英文名；
 * - 选择后存 ISO 代码；历史自由文本作为额外选项原样展示与保留；
 * - 「未设置」选项与右侧清除按钮都能清空。
 */
export function RegionSelect({ label, value, onChange, fieldClassName = '', id }: RegionSelectProps) {
  const { locale, t } = useI18n();
  const generatedId = useId();
  const fieldId = id ?? generatedId;
  const labelId = `${fieldId}-label`;
  const listId = `${fieldId}-listbox`;
  const rootRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);

  const isLegacy = value !== '' && !isRegionCode(value);
  const selectedLabel = value === ''
    ? t('me.profile.regionUnset')
    : isLegacy
      ? value
      : regionDisplayName(value, locale);

  const entries = useMemo<RegionEntry[]>(() => {
    const unsetLabel = t('me.profile.regionUnset');
    const all: RegionEntry[] = [
      { value: '', label: unsetLabel, search: `${unsetLabel} unset none`.toLowerCase(), isCode: false },
    ];
    if (isLegacy) {
      // 历史自由文本不是 ISO 代码：原样展示，且仍可被重新选中。
      all.push({ value, label: value, search: value.toLowerCase(), isCode: false });
    }
    for (const option of regionOptions(locale)) {
      all.push({ value: option.code, label: option.label, search: option.search, isCode: true });
    }
    const needle = query.trim().toLowerCase();
    return needle ? all.filter((entry) => entry.search.includes(needle)) : all;
  }, [isLegacy, locale, query, t, value]);

  const activeEntry = entries[activeIndex];

  useEffect(() => {
    if (!open) {
      return;
    }
    const selectedIndex = entries.findIndex((entry) => entry.value === value);
    setActiveIndex(selectedIndex >= 0 ? selectedIndex : 0);
  }, [entries, open, value]);

  useEffect(() => {
    if (open) {
      searchRef.current?.focus();
    }
  }, [open]);

  useEffect(() => {
    if (!open) {
      return;
    }
    function handlePointerDown(event: MouseEvent) {
      if (!rootRef.current?.contains(event.target as Node)) {
        setOpen(false);
        setQuery('');
      }
    }
    document.addEventListener('mousedown', handlePointerDown);
    return () => document.removeEventListener('mousedown', handlePointerDown);
  }, [open]);

  function closeAndFocusTrigger() {
    setOpen(false);
    setQuery('');
    triggerRef.current?.focus();
  }

  function select(entry: RegionEntry) {
    onChange(entry.value);
    setOpen(false);
    setQuery('');
    triggerRef.current?.focus();
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Escape') {
      event.preventDefault();
      closeAndFocusTrigger();
      return;
    }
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
              setOpen((current) => !current);
            }}
            onKeyDown={(event) => {
              if (event.key === 'ArrowDown' && !open) {
                event.preventDefault();
                setOpen(true);
              }
            }}
          >
            <span className={value === '' ? 'region-field-placeholder' : undefined}>{selectedLabel}</span>
          </button>
          {value !== '' ? (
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

        {open ? (
          <div className="region-field-popover">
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
            <ul id={listId} role="listbox" aria-label={t('me.region.optionsAria')} className="region-field-list">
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
                    aria-selected={entry.value === value}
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
        ) : null}
      </div>
    </div>
  );
}
