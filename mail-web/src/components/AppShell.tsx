import {
  Bot,
  Building2,
  CreditCard,
  LayoutGrid,
  LogOut,
  Mail,
  Menu,
  Plug,
  X,
  type LucideIcon,
} from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { useI18n, type TranslationKey } from '../i18n';
import { Link, useLocation, useNavigate } from '../router';
import { initials, shortId } from '../utils/format';
import { Brand } from './Brand';
import { SiteLegal } from './SiteLegal';

type NavItem = {
  to: string;
  labelKey: TranslationKey;
  en: string;
  icon: LucideIcon;
  active: (pathname: string) => boolean;
};

const NAV_ITEMS: NavItem[] = [
  { to: '/', labelKey: 'nav.overview', en: 'Overview', icon: LayoutGrid, active: (path) => path === '/' },
  {
    to: '/mailboxes',
    labelKey: 'nav.mailboxes',
    en: 'Mailboxes',
    icon: Mail,
    active: (path) => path === '/mailboxes' || path.startsWith('/mailboxes/'),
  },
  {
    to: '/organizations',
    labelKey: 'nav.organizations',
    en: 'Organizations',
    icon: Building2,
    active: (path) => path === '/organizations' || path.startsWith('/organizations/'),
  },
  {
    to: '/integrations',
    labelKey: 'nav.integrations',
    en: 'Integrations',
    icon: Plug,
    active: (path) => path === '/integrations' || path.startsWith('/integrations/'),
  },
  {
    to: '/billing',
    labelKey: 'nav.billing',
    en: 'Billing',
    icon: CreditCard,
    active: (path) => path === '/billing' || path.startsWith('/billing/'),
  },
];

function normalizePath(pathname: string): string {
  if (pathname.length > 1 && pathname.endsWith('/')) {
    return pathname.replace(/\/+$/, '') || '/';
  }
  return pathname || '/';
}

function routeMeta(pathname: string): { labelKey: TranslationKey; en: string } {
  const path = normalizePath(pathname);
  if (path === '/') return { labelKey: 'nav.overview', en: 'Overview' };
  if (path === '/mailboxes') return { labelKey: 'nav.mailboxes', en: 'Mailboxes' };
  if (path === '/organizations') return { labelKey: 'nav.organizations', en: 'Organizations' };
  if (path === '/integrations') return { labelKey: 'nav.integrations', en: 'Integrations' };
  if (path === '/billing') return { labelKey: 'nav.billing', en: 'Billing' };
  if (path === '/billing/success') return { labelKey: 'nav.billingSuccess', en: 'Billing · Receipt' };
  return { labelKey: 'nav.agentMail', en: 'Agent Mail' };
}

export function AppShell({ children }: { children: ReactNode }) {
  const [navOpen, setNavOpen] = useState(false);
  const { pathname } = useLocation();
  const { agent } = useMailData();
  const { session } = useAuth();
  const { t, locale } = useI18n();
  const meta = routeMeta(pathname);
  const normalized = normalizePath(pathname);

  useEffect(() => {
    setNavOpen(false);
  }, [pathname]);

  useEffect(() => {
    if (!navOpen) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setNavOpen(false);
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [navOpen]);

  return (
    <div className="shell">
      <Sidebar open={navOpen} onClose={() => setNavOpen(false)} />
      <div className="shell__main">
        <header className="topbar">
          <div className="topbar__left">
            <button
              type="button"
              className="icon-btn topbar__menu"
              onClick={() => setNavOpen(true)}
              aria-label={t('shell.menuOpen')}
              aria-expanded={navOpen}
            >
              <Menu size={19} aria-hidden="true" />
            </button>
            <img
              className="topbar__emblem"
              src="/brand/mail-emblem.svg"
              alt=""
              width={30}
              height={30}
              decoding="async"
            />
            <div className="topbar__crumb">
              {locale === 'zh-CN' ? (
                <>
                  <span className="topbar__crumb-en mono">{meta.en}</span>
                  <span className="topbar__crumb-sep" aria-hidden="true">
                    /
                  </span>
                </>
              ) : null}
              <span className="topbar__crumb-label">{t(meta.labelKey)}</span>
            </div>
          </div>
          {agent ? (
            <div
              className="agent-chip"
              aria-label={t('shell.agentChipAria', {
                name: agent.display_name || agent.email,
                id: agent.agent_id,
              })}
              title={agent.agent_id}
            >
              <span className="agent-chip__icon" aria-hidden="true">
                <Bot size={15} />
              </span>
              <span className="agent-chip__text">
                <span className="agent-chip__name">{agent.display_name || agent.email}</span>
                <span className="agent-chip__id mono">{shortId(agent.agent_id)}</span>
              </span>
              <span className="agent-chip__dot" aria-hidden="true" />
            </div>
          ) : (
            <div className="agent-chip agent-chip--empty">
              <span className="agent-chip__icon" aria-hidden="true">
                <Bot size={15} />
              </span>
              <span className="agent-chip__text">
                <span className="agent-chip__name">{t('shell.agentNone')}</span>
                <span className="agent-chip__id mono">{t('shell.agentNoneId')}</span>
              </span>
            </div>
          )}
        </header>
        <main className="content" key={normalized}>
          {children}
        </main>
        <footer className="site-footer">
          <SiteLegal />
        </footer>
        {session ? <span className="sr-only">{t('shell.signedInAs', { email: session.user.email })}</span> : null}
      </div>
    </div>
  );
}

function Sidebar({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { session, logout } = useAuth();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const { t, locale } = useI18n();
  const path = normalizePath(pathname);
  const user = session?.user;

  return (
    <>
      {open ? (
        <button type="button" className="nav-overlay" aria-label={t('shell.navClose')} onClick={onClose} />
      ) : null}
      <aside className={`sidebar${open ? ' sidebar--open' : ''}`} aria-label={t('shell.navAria')}>
        <div className="sidebar__brand">
          <Brand />
          <button type="button" className="icon-btn sidebar__close" onClick={onClose} aria-label={t('shell.navClose')}>
            <X size={18} aria-hidden="true" />
          </button>
        </div>

        <nav className="nav" aria-label={t('shell.workspaceAria')}>
          <p className="nav__heading mono">WORKSPACE</p>
          {NAV_ITEMS.map((item) => {
            const active = item.active(path);
            const Icon = item.icon;
            return (
              <Link
                key={item.to}
                to={item.to}
                className={`nav-item${active ? ' nav-item--active' : ''}`}
                aria-current={active ? 'page' : undefined}
                onClick={onClose}
              >
                <span className="nav-item__icon" aria-hidden="true">
                  <Icon size={17} />
                </span>
                <span className="nav-item__text">
                  <span className="nav-item__label">{t(item.labelKey)}</span>
                  {locale === 'zh-CN' ? <span className="nav-item__en mono">{item.en}</span> : null}
                </span>
              </Link>
            );
          })}
        </nav>

        <div className="sidebar__note">
          <p className="eyebrow eyebrow--small">AGENT MAIL</p>
          <p>{t('shell.sidebarNote')}</p>
        </div>

        <div className="sidebar__foot">
          <div className="sidebar__user">
            <span className="avatar avatar--sm" aria-hidden="true">
              {initials(user?.displayName || user?.email || '?')}
            </span>
            <span className="sidebar__user-text">
              <span className="sidebar__user-name">{user?.displayName || t('shell.userFallback')}</span>
              <span className="sidebar__user-email mono">{user?.email || ''}</span>
            </span>
            <button
              type="button"
              className="icon-btn"
              onClick={() => {
                logout();
                navigate('/login', { replace: true });
              }}
              aria-label={t('shell.logout')}
              title={t('shell.logout')}
            >
              <LogOut size={16} aria-hidden="true" />
            </button>
          </div>
          <p className="sidebar__tagline mono">human console · v1</p>
        </div>
      </aside>
    </>
  );
}
