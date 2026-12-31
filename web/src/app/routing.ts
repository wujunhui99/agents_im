import { useCallback, useEffect, useState } from 'react';

/**
 * Single source of truth for the end-user SPA routes.
 *
 * The shell is URL-driven so a refresh, browser back or deep link lands on the
 * same screen. Messages are the only nested resource (`/chats/:id`); the rest
 * are top-level destinations or full-page overlays.
 */
export type AppRoute =
  | { name: 'messages'; conversationId?: string | null }
  | { name: 'contacts' }
  | { name: 'me' }
  | { name: 'organizations' }
  | { name: 'feedback' }
  | { name: 'credit' }
  | { name: 'subscription' };

export type TopLevelTab = 'messages' | 'contacts' | 'me';

export const ROUTES = {
  // `/messages` is a backend API prefix (Vite/nginx proxy), so the SPA uses
  // `/chats` for the messages tab to keep deep links and refresh working.
  messages: '/chats',
  contacts: '/contacts',
  // `/me` is an api-gateway prefix on both production hosts, so the Me tab
  // uses `/profile`; `/me/credit` keeps its legacy path.
  me: '/profile',
  // `/organizations` is an api-gateway prefix; the workspace manager lives at
  // `/workspaces` so a refresh never lands on the API.
  organizations: '/workspaces',
  feedback: '/feedback',
  credit: '/me/credit',
  subscription: '/me/subscription',
} as const;

export function normalizePathname(pathname: string): string {
  if (!pathname) {
    return '/';
  }
  const trimmed = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  return trimmed || '/';
}

export function parseRoute(pathname: string = window.location.pathname): AppRoute {
  const path = normalizePathname(pathname);
  if (path === '/chats' || path === '/messages' || path === '/') {
    return { name: 'messages', conversationId: null };
  }
  if (path.startsWith('/chats/') || path.startsWith('/messages/')) {
    const raw = path.startsWith('/chats/') ? path.slice('/chats/'.length) : path.slice('/messages/'.length);
    let conversationId = raw;
    try {
      conversationId = decodeURIComponent(raw);
    } catch {
      // Keep the raw segment; an invalid id simply will not resolve to a thread.
    }
    return { name: 'messages', conversationId: conversationId || null };
  }
  if (path === '/contacts') {
    return { name: 'contacts' };
  }
  if (path === '/profile' || path === '/me') {
    return { name: 'me' };
  }
  if (path === '/me/credit') {
    return { name: 'credit' };
  }
  if (path === '/me/subscription') {
    return { name: 'subscription' };
  }
  if (path === '/workspaces' || path.startsWith('/workspaces/')) {
    return { name: 'organizations' };
  }
  if (path === '/organizations') {
    // Legacy in-app link from the UAT shell; never rendered by production.
    return { name: 'organizations' };
  }
  if (path === '/feedback') {
    return { name: 'feedback' };
  }
  // Unknown in-app paths fall back to the messages tab instead of a blank
  // screen (retired deep links land on a real page rather than a dead route).
  return { name: 'messages', conversationId: null };
}

export function routePath(route: AppRoute): string {
  switch (route.name) {
    case 'messages':
      return route.conversationId
        ? `${ROUTES.messages}/${encodeURIComponent(route.conversationId)}`
        : ROUTES.messages;
    case 'contacts':
      return ROUTES.contacts;
    case 'me':
      return ROUTES.me;
    case 'organizations':
      return ROUTES.organizations;
    case 'feedback':
      return ROUTES.feedback;
    case 'credit':
      return ROUTES.credit;
    case 'subscription':
      return ROUTES.subscription;
  }
}

/** The bottom/top-level tab that owns a route (null for full-page overlays). */
export function tabForRoute(route: AppRoute): TopLevelTab | null {
  switch (route.name) {
    case 'messages':
      return 'messages';
    case 'contacts':
      return 'contacts';
    case 'me':
      return 'me';
    default:
      return null;
  }
}

export function isFullPageRoute(route: AppRoute): boolean {
  return (
    route.name === 'feedback' ||
    route.name === 'credit' ||
    route.name === 'subscription' ||
    route.name === 'organizations'
  );
}

export type NavigationOptions = {
  replace?: boolean;
};

/**
 * Push/replace browser history and notify local subscribers. The shell reads
 * the path from history, so refresh + back are handled by the same parser.
 */
export function navigateTo(path: string, options: NavigationOptions = {}) {
  const current = `${window.location.pathname}${window.location.search}`;
  const next = path;
  if (normalizePathname(current.split('?')[0]) !== normalizePathname(path.split('?')[0])) {
    if (options.replace) {
      window.history.replaceState({ path: next }, '', next);
    } else {
      window.history.pushState({ path: next }, '', next);
    }
  }
  window.dispatchEvent(new PopStateEvent('popstate'));
}

export function useAppRoute() {
  const [route, setRoute] = useState<AppRoute>(() => parseRoute());

  useEffect(() => {
    function sync() {
      setRoute(parseRoute());
    }
    window.addEventListener('popstate', sync);
    return () => window.removeEventListener('popstate', sync);
  }, []);

  const navigate = useCallback((next: AppRoute, options: NavigationOptions = {}) => {
    navigateTo(routePath(next), options);
    setRoute(next);
  }, []);

  return { route, navigate };
}
