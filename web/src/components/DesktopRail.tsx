import type { ComponentType, ReactNode } from 'react';
import { MessageCircle, Sparkles } from 'lucide-react';
import { useI18n } from '../i18n';
import { Avatar } from './ui/Avatar';

export type RailTabDefinition<T extends string> = {
  key: T;
  label: string;
  icon: ComponentType<{ size?: number; strokeWidth?: number }>;
};

type DesktopRailProps<T extends string> = {
  tabs: RailTabDefinition<T>[];
  activeTab: T;
  onNavigate: (tab: T) => void;
  workspace: ReactNode;
  onOpenMoments: () => void;
  momentsActive: boolean;
  userLabel: string;
  userAvatarUrl?: string;
  onOpenMe: () => void;
};

/**
 * Desktop-only primary navigation. Visible at >=1024px where the bottom TabBar
 * is hidden; on smaller screens the TabBar remains the primary navigation.
 */
export function DesktopRail<T extends string>({
  tabs,
  activeTab,
  onNavigate,
  workspace,
  onOpenMoments,
  momentsActive,
  userLabel,
  userAvatarUrl,
  onOpenMe,
}: DesktopRailProps<T>) {
  const { t } = useI18n();

  return (
    <aside className="desktop-rail" aria-label={t('nav.aria.rail')}>
      <div className="rail-brand">
        <span className="rail-logo" aria-hidden="true">
          <MessageCircle size={22} />
        </span>
        <span className="rail-brand-copy">
          <strong>{t('common.app.name')}</strong>
          <span>{t('common.app.tagline')}</span>
        </span>
      </div>

      <nav className="rail-nav" aria-label={t('nav.aria.rail')}>
        {tabs.map((tab) => {
          const Icon = tab.icon;
          const active = tab.key === activeTab;
          return (
            <button
              key={tab.key}
              type="button"
              className={`rail-nav-item${active ? ' active' : ''}`}
              aria-current={active ? 'page' : undefined}
              onClick={() => onNavigate(tab.key)}
            >
              <Icon size={20} strokeWidth={active ? 2.4 : 2} />
              <span>{tab.label}</span>
            </button>
          );
        })}
      </nav>

      <div className="rail-section">{workspace}</div>

      <button
        type="button"
        className={`rail-moments${momentsActive ? ' active' : ''}`}
        aria-current={momentsActive ? 'page' : undefined}
        onClick={onOpenMoments}
      >
        <Sparkles size={18} aria-hidden="true" />
        <span>{t('nav.moments')}</span>
      </button>

      <button type="button" className="rail-user" onClick={onOpenMe}>
        <Avatar label={userLabel.slice(0, 1).toUpperCase()} color="green" src={userAvatarUrl} alt="" />
        <span className="rail-user-copy">
          <strong>{userLabel}</strong>
          <span>{t('nav.me')}</span>
        </span>
      </button>
    </aside>
  );
}
