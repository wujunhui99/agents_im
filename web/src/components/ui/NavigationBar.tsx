import { useRef, type ComponentType, type KeyboardEvent } from 'react';
import { useI18n } from '../../i18n';

export type NavigationTabDefinition<T extends string> = {
  key: T;
  label: string;
  icon: ComponentType<{ size?: number; strokeWidth?: number }>;
};

type NavigationBarProps<T extends string> = {
  tabs: NavigationTabDefinition<T>[];
  activeTab: T;
  onChange: (tab: T) => void;
};

/**
 * WAI-ARIA tab list: roving tabindex, arrow/Home/End navigation and
 * aria-controls pointing at each tab panel.
 */
export function NavigationBar<T extends string>({ tabs, activeTab, onChange }: NavigationBarProps<T>) {
  const { t } = useI18n();
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  function handleKeyDown(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const lastIndex = tabs.length - 1;
    let nextIndex: number | null = null;
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') {
      nextIndex = index === lastIndex ? 0 : index + 1;
    } else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') {
      nextIndex = index === 0 ? lastIndex : index - 1;
    } else if (event.key === 'Home') {
      nextIndex = 0;
    } else if (event.key === 'End') {
      nextIndex = lastIndex;
    }
    if (nextIndex === null) {
      return;
    }
    event.preventDefault();
    const nextTab = tabs[nextIndex];
    onChange(nextTab.key);
    itemRefs.current[nextIndex]?.focus();
  }

  return (
    <nav className="md-navigation-bar tab-bar" role="tablist" aria-label={t('nav.aria.tabs')}>
      {tabs.map((tab, index) => {
        const Icon = tab.icon;
        const selected = activeTab === tab.key;

        return (
          <button
            key={tab.key}
            ref={(node) => {
              itemRefs.current[index] = node;
            }}
            type="button"
            role="tab"
            id={`tab-${tab.key}`}
            aria-controls={`tabpanel-${tab.key}`}
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            className={selected ? 'md-navigation-item tab-item active' : 'md-navigation-item tab-item'}
            onClick={() => onChange(tab.key)}
            onKeyDown={(event) => handleKeyDown(event, index)}
          >
            <span className="md-navigation-indicator">
              <Icon size={22} strokeWidth={selected ? 2.6 : 2.1} />
            </span>
            <span className="md-navigation-label">{tab.label}</span>
          </button>
        );
      })}
    </nav>
  );
}
