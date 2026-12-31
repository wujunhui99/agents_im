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
import { Link, useLocation, useNavigate } from '../router';
import { initials, shortId } from '../utils/format';
import { Brand } from './Brand';
import { SiteLegal } from './SiteLegal';

type NavItem = {
  to: string;
  label: string;
  en: string;
  icon: LucideIcon;
  active: (pathname: string) => boolean;
};

const NAV_ITEMS: NavItem[] = [
  { to: '/', label: '总览', en: 'Overview', icon: LayoutGrid, active: (path) => path === '/' },
  {
    to: '/mailboxes',
    label: '邮箱',
    en: 'Mailboxes',
    icon: Mail,
    active: (path) => path === '/mailboxes' || path.startsWith('/mailboxes/'),
  },
  {
    to: '/organizations',
    label: '组织',
    en: 'Organizations',
    icon: Building2,
    active: (path) => path === '/organizations' || path.startsWith('/organizations/'),
  },
  {
    to: '/integrations',
    label: '集成',
    en: 'Integrations',
    icon: Plug,
    active: (path) => path === '/integrations' || path.startsWith('/integrations/'),
  },
  {
    to: '/billing',
    label: '账单',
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

function routeMeta(pathname: string): { label: string; en: string } {
  const path = normalizePath(pathname);
  if (path === '/') return { label: '总览', en: 'Overview' };
  if (path === '/mailboxes') return { label: '邮箱', en: 'Mailboxes' };
  if (path === '/organizations') return { label: '组织', en: 'Organizations' };
  if (path === '/integrations') return { label: '集成', en: 'Integrations' };
  if (path === '/billing') return { label: '账单', en: 'Billing' };
  if (path === '/billing/success') return { label: '支付结果', en: 'Billing · Receipt' };
  return { label: 'Agent Mail', en: 'Overview' };
}

export function AppShell({ children }: { children: ReactNode }) {
  const [navOpen, setNavOpen] = useState(false);
  const { pathname } = useLocation();
  const { agent } = useMailData();
  const { session } = useAuth();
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
              aria-label="打开导航"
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
              <span className="topbar__crumb-en mono">{meta.en}</span>
              <span className="topbar__crumb-sep" aria-hidden="true">
                /
              </span>
              <span className="topbar__crumb-label">{meta.label}</span>
            </div>
          </div>
          {agent ? (
            <div
              className="agent-chip"
              aria-label={`当前 Agent：${agent.display_name || agent.email}（${agent.agent_id}）`}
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
                <span className="agent-chip__name">尚未关联 Agent</span>
                <span className="agent-chip__id mono">no agent</span>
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
        {session ? <span className="sr-only">已登录：{session.user.email}</span> : null}
      </div>
    </div>
  );
}

function Sidebar({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { session, logout } = useAuth();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const path = normalizePath(pathname);
  const user = session?.user;

  return (
    <>
      {open ? (
        <button type="button" className="nav-overlay" aria-label="关闭导航" onClick={onClose} />
      ) : null}
      <aside className={`sidebar${open ? ' sidebar--open' : ''}`} aria-label="主导航">
        <div className="sidebar__brand">
          <Brand />
          <button type="button" className="icon-btn sidebar__close" onClick={onClose} aria-label="关闭导航">
            <X size={18} aria-hidden="true" />
          </button>
        </div>

        <nav className="nav" aria-label="工作台">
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
                  <span className="nav-item__label">{item.label}</span>
                  <span className="nav-item__en mono">{item.en}</span>
                </span>
              </Link>
            );
          })}
        </nav>

        <div className="sidebar__note">
          <p className="eyebrow eyebrow--small">AGENT MAIL</p>
          <p>每个免费账号共 3 个免费邮箱（每个 Agent 最多 1 个，@agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个），可按年购买额外额度。</p>
        </div>

        <div className="sidebar__foot">
          <div className="sidebar__user">
            <span className="avatar avatar--sm" aria-hidden="true">
              {initials(user?.displayName || user?.email || '?')}
            </span>
            <span className="sidebar__user-text">
              <span className="sidebar__user-name">{user?.displayName || '已登录用户'}</span>
              <span className="sidebar__user-email mono">{user?.email || ''}</span>
            </span>
            <button
              type="button"
              className="icon-btn"
              onClick={() => {
                logout();
                navigate('/login', { replace: true });
              }}
              aria-label="退出登录"
              title="退出登录"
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
